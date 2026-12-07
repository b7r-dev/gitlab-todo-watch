// Package gitlab talks to the GitLab REST API directly.
//
// The watcher only needs two things from GitLab: the current user's to-do
// list and the ability to mark a to-do done. Keeping that small surface here
// means GitLab's API—not a particular glab release—is the compatibility
// boundary.
package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/b7r-dev/gitlab-todo-watch/internal/config"
)

const (
	DefaultPerPage = 100
	maxPages       = 100
	pageWorkers    = 8

	requestTimeout = 30 * time.Second
	maxBodyBytes   = 8 << 20
)

// Todo mirrors GitLab's to-do object.
type Todo struct {
	ID         int64      `json:"id"`
	Project    *Project   `json:"project"`
	Group      *Group     `json:"group"`
	Author     *User      `json:"author"`
	ActionName string     `json:"action_name"`
	TargetType string     `json:"target_type"`
	Target     *Target    `json:"target"`
	TargetURL  string     `json:"target_url"`
	Body       string     `json:"body"`
	State      string     `json:"state"`
	CreatedAt  *time.Time `json:"created_at"`
	UpdatedAt  *time.Time `json:"updated_at"`
}

type Project struct {
	ID                int64  `json:"id"`
	Name              string `json:"name"`
	PathWithNamespace string `json:"path_with_namespace"`
	WebURL            string `json:"web_url"`
}

type Group struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	FullPath string `json:"full_path"`
	WebURL   string `json:"web_url"`
}

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
}

type Target struct {
	IID         int64  `json:"iid"`
	Title       string `json:"title"`
	Description string `json:"description"`
	State       string `json:"state"`
	WebURL      string `json:"web_url"`
	Reference   string `json:"reference"`
}

// ProjectPath returns the project (or group) path shown in the UI.
func (t Todo) ProjectPath() string {
	switch {
	case t.Project != nil && t.Project.PathWithNamespace != "":
		return t.Project.PathWithNamespace
	case t.Group != nil && t.Group.FullPath != "":
		return t.Group.FullPath
	case t.Project != nil:
		return t.Project.Name
	case t.Group != nil:
		return t.Group.Name
	}
	return ""
}

// Title returns a human-readable title for the to-do subject.
func (t Todo) Title() string {
	if t.Target != nil && strings.TrimSpace(t.Target.Title) != "" {
		return strings.TrimSpace(t.Target.Title)
	}
	if body := strings.TrimSpace(t.Body); body != "" {
		return firstLine(body)
	}
	return fmt.Sprintf("%s #%d", t.TargetType, t.ID)
}

// Ref returns a compact reference such as "group/project!42".
func (t Todo) Ref() string {
	path := t.ProjectPath()
	if short := t.ShortRef(); short != "" {
		return path + short
	}
	return path
}

// ShortRef returns just the target reference, such as "!42" or "#7". It is
// used when the project path is already visible, for example in a grouped
// list where the project is the group header.
func (t Todo) ShortRef() string {
	if t.Target == nil || t.Target.IID <= 0 {
		return ""
	}
	switch t.TargetType {
	case "MergeRequest":
		return fmt.Sprintf("!%d", t.Target.IID)
	case "Issue":
		return fmt.Sprintf("#%d", t.Target.IID)
	}
	return ""
}

// Description returns the most useful free-text snippet for the detail pane.
func (t Todo) Description() string {
	if t.Target != nil {
		if d := normalizeSpace(t.Target.Description); d != "" {
			return d
		}
	}
	if b := normalizeSpace(t.Body); b != "" {
		return b
	}
	return ""
}

// AuthorName returns the author's username, falling back to their name.
func (t Todo) AuthorName() string {
	if t.Author == nil {
		return ""
	}
	if t.Author.Username != "" {
		return t.Author.Username
	}
	return t.Author.Name
}

// SearchText is the lower-cased blob used by the client-side filter.
func (t Todo) SearchText() string {
	parts := []string{
		t.Title(), t.ProjectPath(), t.Ref(), t.ActionName,
		t.TargetType, t.AuthorName(), t.Description(),
	}
	if t.Target != nil {
		parts = append(parts, t.Target.Reference, t.Target.State)
	}
	return strings.ToLower(strings.Join(parts, " "))
}

// Age returns a compact human-readable age.
func (t Todo) Age(now time.Time) string {
	if t.CreatedAt == nil {
		return ""
	}
	return HumanAge(now.Sub(*t.CreatedAt))
}

// HumanAge formats a duration as "now", "5m", "3h", "2d", and so on.
func HumanAge(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dw", int(d.Hours()/(24*7)))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo", int(d.Hours()/(24*30)))
	default:
		return fmt.Sprintf("%dy", int(d.Hours()/(24*365)))
	}
}

// APIError is a non-2xx response from GitLab.
type APIError struct {
	StatusCode int
	Message    string
	Method     string
	URL        string
}

func (e *APIError) Error() string {
	status := http.StatusText(e.StatusCode)
	if status == "" {
		status = "HTTP error"
	}
	msg := fmt.Sprintf("GitLab API %s: %d %s", e.Method, e.StatusCode, status)
	if e.Message != "" {
		msg += ": " + e.Message
	}
	return msg
}

// IsAuth reports whether the token was rejected.
func (e *APIError) IsAuth() bool {
	return e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden
}

// SetupError is an error the UI can explain with a concrete next step.
type SetupError struct {
	Summary string
	Hint    string
	Detail  string
	Err     error
}

func (e *SetupError) Error() string {
	if e.Detail == "" {
		return e.Summary
	}
	return e.Summary + ": " + e.Detail
}

func (e *SetupError) Unwrap() error { return e.Err }

// Options selects which to-dos to fetch.
type Options struct {
	State   string // pending, done, all ("" means all)
	Action  string // assigned, mentioned, ...
	Type    string // Issue, MergeRequest
	PerPage int
}

// Client is a small GitLab REST client. It is safe for concurrent page
// requests but not for concurrent reconfiguration.
type Client struct {
	baseURL string
	token   string
	opts    Options
	http    *http.Client
}

// New creates a client for host (for example https://gitlab.com).
func New(host, token string, opts Options) (*Client, error) {
	baseURL, err := config.NormalizeHost(host)
	if err != nil {
		return nil, err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("GitLab token is empty")
	}
	if opts.State == "" {
		opts.State = "all"
	}
	if opts.PerPage <= 0 || opts.PerPage > DefaultPerPage {
		opts.PerPage = DefaultPerPage
	}
	return &Client{
		baseURL: baseURL,
		token:   token,
		opts:    opts,
		http:    &http.Client{Timeout: requestTimeout},
	}, nil
}

// SetHTTPClient lets tests (or callers with custom transport needs) replace
// the default HTTP client.
func (c *Client) SetHTTPClient(client *http.Client) { c.http = client }

func (c *Client) State() string  { return c.opts.State }
func (c *Client) Action() string { return c.opts.Action }
func (c *Client) Type() string   { return c.opts.Type }

// Check verifies the token by fetching the current user.
func (c *Client) Check(ctx context.Context) error {
	if _, err := c.CurrentUser(ctx); err != nil {
		return c.withAuthHint(err)
	}
	return nil
}

// CurrentUser returns the owner of the configured token.
func (c *Client) CurrentUser(ctx context.Context) (User, error) {
	_, body, err := c.request(ctx, http.MethodGet, "/user", nil)
	if err != nil {
		return User{}, err
	}
	var user User
	if err := json.Unmarshal(body, &user); err != nil {
		return User{}, fmt.Errorf("parse current user: %w", err)
	}
	return user, nil
}

// List fetches the to-do list. GitLab returns the total page count, so after
// page one the remaining pages can be fetched in parallel.
func (c *Client) List(ctx context.Context) ([]Todo, error) {
	baseQuery := url.Values{}
	baseQuery.Set("per_page", strconv.Itoa(c.opts.PerPage))
	if c.opts.State != "" && c.opts.State != "all" {
		baseQuery.Set("state", c.opts.State)
	}
	if c.opts.Action != "" {
		baseQuery.Set("action", c.opts.Action)
	}
	if c.opts.Type != "" {
		baseQuery.Set("type", c.opts.Type)
	}

	first, header, err := c.fetchPage(ctx, baseQuery, 1)
	if err != nil {
		return nil, c.withAuthHint(err)
	}

	total := headerInt(header, "X-Total-Pages")
	if total < 1 {
		total = 1
	}
	if total > maxPages {
		total = maxPages
	}
	if total == 1 {
		return first, nil
	}

	pages := make([][]Todo, total)
	pages[0] = first

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
		sem      = make(chan struct{}, pageWorkers)
	)
	for page := 2; page <= total; page++ {
		wg.Add(1)
		go func(page int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			todos, _, err := c.fetchPage(ctx, baseQuery, page)
			if err != nil {
				errOnce.Do(func() {
					firstErr = err
					cancel()
				})
				return
			}
			pages[page-1] = todos
		}(page)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, c.withAuthHint(firstErr)
	}

	all := make([]Todo, 0, len(first)+total*c.opts.PerPage)
	for _, page := range pages {
		all = append(all, page...)
	}
	return all, nil
}

// MarkDone marks a single to-do item as done.
func (c *Client) MarkDone(ctx context.Context, id int64) error {
	path := "/todos/" + strconv.FormatInt(id, 10) + "/mark_as_done"
	_, _, err := c.request(ctx, http.MethodPost, path, nil)
	return c.withAuthHint(err)
}

func (c *Client) fetchPage(ctx context.Context, baseQuery url.Values, page int) ([]Todo, http.Header, error) {
	query := url.Values{}
	for key, values := range baseQuery {
		query[key] = append([]string(nil), values...)
	}
	query.Set("page", strconv.Itoa(page))

	response, body, err := c.request(ctx, http.MethodGet, "/todos", query)
	if err != nil {
		return nil, nil, err
	}

	if len(body) == 0 {
		return nil, response.Header, nil
	}
	var todos []Todo
	if err := json.Unmarshal(body, &todos); err != nil {
		return nil, nil, fmt.Errorf("parse to-do list: %w", err)
	}
	return todos, response.Header, nil
}

func (c *Client) request(ctx context.Context, method, path string, query url.Values) (*http.Response, []byte, error) {
	endpoint := c.baseURL + "/api/v4" + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	request, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "gitlab-todo-watch")

	response, err := c.http.Do(request)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, nil, fmt.Errorf("GitLab request timed out after %s", requestTimeout)
		}
		return nil, nil, fmt.Errorf("request GitLab: %w", err)
	}
	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(response.Body, maxBodyBytes))
	if err != nil {
		return nil, nil, fmt.Errorf("read GitLab response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return response, nil, &APIError{
			StatusCode: response.StatusCode,
			Message:    apiMessage(body),
			Method:     method,
			URL:        endpoint,
		}
	}
	return response, body, nil
}

func (c *Client) withAuthHint(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.IsAuth() {
		return &SetupError{
			Summary: "GitLab rejected the configured token",
			Hint:    "Run `gitlab-todo-watch --setup` (or edit ~/.config/gitlab-todo-watch/config.json) with a valid token.",
			Detail:  apiErr.Message,
			Err:     err,
		}
	}
	return err
}

func apiMessage(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var payload struct {
		Message          any    `json:"message"`
		Error            any    `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &payload); err == nil {
		if msg := valueString(payload.Message); msg != "" {
			return msg
		}
		if msg := valueString(payload.Error); msg != "" {
			return msg
		}
		if payload.ErrorDescription != "" {
			return payload.ErrorDescription
		}
	}
	text := strings.Join(strings.Fields(string(body)), " ")
	if len(text) > 300 {
		text = text[:300] + "…"
	}
	return text
}

func valueString(value any) string {
	switch value := value.(type) {
	case string:
		return value
	case []any:
		parts := make([]string, 0, len(value))
		for _, item := range value {
			parts = append(parts, valueString(item))
		}
		return strings.Join(parts, "; ")
	case map[string]any:
		parts := make([]string, 0, len(value))
		for key, item := range value {
			parts = append(parts, key+": "+valueString(item))
		}
		return strings.Join(parts, "; ")
	}
	return ""
}

func headerInt(header http.Header, name string) int {
	value := strings.TrimSpace(header.Get(name))
	if value == "" {
		return 0
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0
	}
	return number
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
