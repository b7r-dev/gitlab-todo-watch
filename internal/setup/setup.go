// Package setup handles first-run configuration. It can import credentials
// from an existing glab config, or prompt for a token directly. glab itself
// is never executed; it is only a convenient place to find a token.
package setup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
	"gopkg.in/yaml.v3"

	"github.com/b7r-dev/gitlab-todo-watch/internal/config"
	"github.com/b7r-dev/gitlab-todo-watch/internal/gitlab"
)

// Candidate is a credential found in a glab configuration file.
//
// OAuth candidates deliberately carry no Token: the watcher never reuses or
// rotates glab's OAuth session. Setup uses them only to identify the host and
// explain why a personal access token is needed.
type Candidate struct {
	Host      string
	Token     string
	Username  string
	Source    string
	OAuth     bool
	ExpiresAt time.Time
}

// Options controls the interactive setup flow.
type Options struct {
	In          io.Reader
	Out         io.Writer
	DefaultHost string
}

// Run configures the watcher and saves ~/.config/gitlab-todo-watch/config.json.
func Run(ctx context.Context, opts Options) (config.Config, error) {
	if opts.In == nil {
		opts.In = os.Stdin
	}
	if opts.Out == nil {
		opts.Out = os.Stderr
	}
	if opts.DefaultHost == "" {
		opts.DefaultHost = "https://gitlab.com"
	}
	p := newPrompter(opts.In, opts.Out)

	fmt.Fprintln(opts.Out, "The watcher needs a GitLab host and access token.")
	fmt.Fprintln(opts.Out, "It can import a token from glab's config, or use one you paste.")
	fmt.Fprintln(opts.Out)

	candidates, notes := DiscoverGlab()
	for _, note := range notes {
		fmt.Fprintln(opts.Out, "note:", note)
	}

	var (
		patCandidates   []Candidate
		oauthCandidates []Candidate
	)
	for _, candidate := range candidates {
		if candidate.OAuth {
			oauthCandidates = append(oauthCandidates, candidate)
		} else {
			patCandidates = append(patCandidates, candidate)
		}
	}

	var chosen *Candidate
	if len(patCandidates) > 0 {
		chosen = p.chooseCandidate(patCandidates)
	}

	if chosen != nil {
		username, err := verify(ctx, chosen.Host, chosen.Token)
		if err == nil {
			cfg, path, err := save(chosen.Host, chosen.Token)
			if err != nil {
				return config.Config{}, err
			}
			fmt.Fprintf(opts.Out, "Authenticated as @%s. Saved to %s\n", username, path)
			return cfg, nil
		}

		var apiErr *gitlab.APIError
		if errors.As(err, &apiErr) && apiErr.IsAuth() {
			fmt.Fprintf(opts.Out, "GitLab rejected the token from %s: %s\n\n", chosen.Source, apiErr.Message)
		} else {
			fmt.Fprintf(opts.Out, "Could not verify the token from %s: %v\n", chosen.Source, err)
			ok, promptErr := p.confirm("Save it anyway?", false)
			if promptErr != nil {
				return config.Config{}, promptErr
			}
			if ok {
				cfg, path, saveErr := save(chosen.Host, chosen.Token)
				if saveErr != nil {
					return config.Config{}, saveErr
				}
				fmt.Fprintf(opts.Out, "Saved to %s\n", path)
				return cfg, nil
			}
			fmt.Fprintln(opts.Out)
		}
	}

	if len(patCandidates) == 0 && len(oauthCandidates) > 0 {
		printOAuthPATExplanation(opts.Out, oauthCandidates[0])
		return p.manualForOAuth(ctx, oauthCandidates[0].Host)
	}

	defaultHost := opts.DefaultHost
	if chosen != nil {
		defaultHost = chosen.Host
	}
	return p.manual(ctx, defaultHost)
}

func printOAuthPATExplanation(out io.Writer, candidate Candidate) {
	host := strings.TrimRight(candidate.Host, "/")
	if !candidate.ExpiresAt.IsZero() && candidate.ExpiresAt.Before(time.Now()) {
		fmt.Fprintf(out, "glab's OAuth session for %s expired at %s.\n",
			host, candidate.ExpiresAt.Local().Format("2006-01-02 15:04"))
	} else {
		fmt.Fprintf(out, "glab is signed in to %s with OAuth.\n", host)
	}
	fmt.Fprintln(out, "This watcher won't reuse that session: glab rotates OAuth tokens, and using")
	fmt.Fprintln(out, "its refresh token here could break glab's login.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Create a personal access token instead:")
	fmt.Fprintf(out, "  %s/-/user_settings/personal_access_tokens\n", host)
	fmt.Fprintln(out, "Scopes: `read_api` (add `api` if you want to mark to-dos done).")
	fmt.Fprintln(out)
}

func (p prompter) manual(ctx context.Context, defaultHost string) (config.Config, error) {
	fmt.Fprintln(p.out, "Enter a GitLab host and a personal access token.")
	fmt.Fprintln(p.out, "The token needs the `read_api` scope (plus `api` if you mark items done).")
	fmt.Fprintln(p.out)

	host, err := p.askHost(defaultHost)
	if err != nil {
		return config.Config{}, err
	}

	fmt.Fprintf(p.out, "Create a token at %s/-/user_settings/personal_access_tokens\n\n", strings.TrimRight(host, "/"))
	return p.manualToken(ctx, host)
}

// manualForOAuth asks only for a token. The OAuth host and the reason for
// rejecting its session were already explained by printOAuthPATExplanation.
func (p prompter) manualForOAuth(ctx context.Context, host string) (config.Config, error) {
	normalized, err := config.NormalizeHost(host)
	if err != nil {
		return config.Config{}, err
	}
	fmt.Fprintf(p.out, "Paste a personal access token for %s.\n", normalized)
	fmt.Fprintln(p.out, "It is used only by this watcher; glab's session stays untouched.")
	fmt.Fprintln(p.out)
	return p.manualToken(ctx, normalized)
}

func (p prompter) askHost(defaultHost string) (string, error) {
	for {
		raw, err := p.line("GitLab host", defaultHost)
		if err != nil {
			return "", err
		}
		normalized, err := config.NormalizeHost(raw)
		if err != nil {
			fmt.Fprintln(p.out, err)
			continue
		}
		return normalized, nil
	}
}

func (p prompter) manualToken(ctx context.Context, host string) (config.Config, error) {
	for attempt := 1; attempt <= 3; attempt++ {
		token, err := p.secret("Access token (input hidden)")
		if err != nil {
			return config.Config{}, err
		}
		if strings.TrimSpace(token) == "" {
			fmt.Fprintln(p.out, "A token is required.")
			continue
		}

		username, err := verify(ctx, host, token)
		if err == nil {
			cfg, path, err := save(host, token)
			if err != nil {
				return config.Config{}, err
			}
			fmt.Fprintf(p.out, "Authenticated as @%s. Saved to %s\n", username, path)
			return cfg, nil
		}

		var apiErr *gitlab.APIError
		if errors.As(err, &apiErr) && apiErr.IsAuth() {
			fmt.Fprintf(p.out, "GitLab rejected that token: %s\n", apiErr.Message)
			continue
		}

		fmt.Fprintf(p.out, "Could not verify the token: %v\n", err)
		ok, promptErr := p.confirm("Save it anyway?", false)
		if promptErr != nil {
			return config.Config{}, promptErr
		}
		if ok {
			cfg, path, saveErr := save(host, token)
			if saveErr != nil {
				return config.Config{}, saveErr
			}
			fmt.Fprintf(p.out, "Saved to %s\n", path)
			return cfg, nil
		}
	}

	return config.Config{}, errors.New("too many invalid tokens")
}

func save(host, token string) (config.Config, string, error) {
	cfg := config.Config{Host: host, Token: token}
	path, err := config.Save(cfg)
	if err != nil {
		return config.Config{}, "", err
	}
	normalized, _ := config.NormalizeHost(cfg.Host)
	cfg.Host = normalized
	return cfg, path, nil
}

func verify(ctx context.Context, host, token string) (string, error) {
	client, err := gitlab.New(host, token, gitlab.Options{})
	if err != nil {
		return "", err
	}
	user, err := client.CurrentUser(ctx)
	if err != nil {
		return "", err
	}
	if user.Username == "" {
		return user.Name, nil
	}
	return user.Username, nil
}

// DiscoverGlab reads glab's YAML config files and returns credentials it can
// find. It deliberately does not invoke the glab binary.
//
// glab can leave a value on a null-tagged YAML node (`token: !!null <value>`)
// after updating a previously blank entry. Typed YAML decoding drops that
// value, so the config is walked as raw yaml.Node values instead.
func DiscoverGlab() ([]Candidate, []string) {
	var (
		candidates []Candidate
		notes      []string
		seen       = map[string]bool{}
	)

	for _, path := range glabConfigPaths() {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}

		file, err := parseGlabConfig(data)
		if err != nil {
			notes = append(notes, fmt.Sprintf("could not parse %s: %v", path, err))
			continue
		}

		add := func(name string, host glabHost) {
			normalized, err := config.NormalizeHost(glabHostURL(name, host))
			if err != nil {
				notes = append(notes, fmt.Sprintf("ignoring %s in %s: %v", name, path, err))
				return
			}

			if host.OAuth {
				// Keep the host so setup can explain why it is asking for a
				// PAT, but never retain glab's OAuth access token.
				key := normalized + "\x00oauth"
				if seen[key] {
					return
				}
				seen[key] = true
				candidates = append(candidates, Candidate{
					Host:      normalized,
					Username:  strings.TrimSpace(host.User),
					Source:    path,
					OAuth:     true,
					ExpiresAt: host.ExpiresAt,
				})
				return
			}

			token := strings.TrimSpace(host.Token)
			if token == "" {
				notes = append(notes, fmt.Sprintf(
					"glab has a host entry for %s in %s but no token in the file (it may be in the OS keyring)",
					normalized, path))
				return
			}
			key := normalized + "\x00" + token
			if seen[key] {
				return
			}
			seen[key] = true
			candidates = append(candidates, Candidate{
				Host:     normalized,
				Token:    token,
				Username: strings.TrimSpace(host.User),
				Source:   path,
			})
		}

		for name, host := range file.Hosts {
			add(name, host)
		}
		// Older glab configs may have a single top-level token.
		if len(file.Hosts) == 0 && (file.Token != "" || file.OAuth) {
			name := file.Host
			if name == "" {
				name = "gitlab.com"
			}
			add(name, glabHost{
				Token:     file.Token,
				User:      file.User,
				OAuth:     file.OAuth,
				ExpiresAt: file.ExpiresAt,
			})
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Host == candidates[j].Host {
			return candidates[i].Username < candidates[j].Username
		}
		// gitlab.com first, then alphabetical.
		if candidates[i].Host == "https://gitlab.com" {
			return true
		}
		if candidates[j].Host == "https://gitlab.com" {
			return false
		}
		return candidates[i].Host < candidates[j].Host
	})
	return candidates, notes
}

func parseGlabConfig(data []byte) (glabFile, error) {
	file := glabFile{Hosts: map[string]glabHost{}}

	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return file, err
	}
	node := derefNode(&root)
	if node == nil {
		return file, nil
	}
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return file, nil
		}
		node = derefNode(node.Content[0])
	}
	if node == nil || node.Kind != yaml.MappingNode {
		return file, errors.New("expected a YAML mapping")
	}

	forEachMap(node, func(key string, value *yaml.Node) {
		switch key {
		case "host":
			file.Host = nodeText(value)
		case "token":
			file.Token = tokenText(value)
		case "user":
			file.User = nodeText(value)
		case "is_oauth2":
			file.OAuth = boolText(value)
		case "oauth2_expiry_date":
			file.ExpiresAt = timeText(value)
		case "hosts":
			forEachMap(value, func(name string, hostNode *yaml.Node) {
				host := glabHost{}
				forEachMap(hostNode, func(hostKey string, hostValue *yaml.Node) {
					switch hostKey {
					case "token":
						host.Token = tokenText(hostValue)
					case "api_host":
						host.APIHost = nodeText(hostValue)
					case "api_protocol":
						host.APIProtocol = nodeText(hostValue)
					case "user":
						host.User = nodeText(hostValue)
					case "is_oauth2":
						host.OAuth = boolText(hostValue)
					case "oauth2_expiry_date":
						host.ExpiresAt = timeText(hostValue)
					}
				})
				file.Hosts[name] = host
			})
		}
	})
	return file, nil
}

func forEachMap(node *yaml.Node, fn func(string, *yaml.Node)) {
	node = derefNode(node)
	if node == nil || node.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		fn(node.Content[i].Value, derefNode(node.Content[i+1]))
	}
}

func derefNode(node *yaml.Node) *yaml.Node {
	for node != nil && node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	return node
}

// nodeText returns a scalar value. Explicitly null values are empty.
func nodeText(node *yaml.Node) string {
	node = derefNode(node)
	if node == nil || node.Kind != yaml.ScalarNode {
		return ""
	}
	value := strings.TrimSpace(node.Value)
	if isNullText(value) {
		return ""
	}
	return value
}

// tokenText is nodeText except it deliberately recovers a value even when the
// node is tagged !!null. glab's config writer can leave a real token there.
func tokenText(node *yaml.Node) string {
	return nodeText(node)
}

func boolText(node *yaml.Node) bool {
	value := strings.TrimSpace(nodeText(node))
	parsed, err := strconv.ParseBool(value)
	return err == nil && parsed
}

func timeText(node *yaml.Node) time.Time {
	value := nodeText(node)
	if value == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func isNullText(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "null", "~":
		return true
	}
	return false
}

func glabConfigPaths() []string {
	var paths []string
	add := func(path string) {
		if path == "" {
			return
		}
		for _, existing := range paths {
			if existing == path {
				return
			}
		}
		paths = append(paths, path)
	}

	if dir := os.Getenv("GLAB_CONFIG_DIR"); dir != "" {
		add(filepath.Join(dir, "config.yml"))
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		add(filepath.Join(xdg, "glab-cli", "config.yml"))
		return paths
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Join(home, ".config", "glab-cli", "config.yml"))
	}
	return paths
}

func glabHostURL(name string, host glabHost) string {
	protocol := strings.TrimSpace(host.APIProtocol)
	if protocol == "" {
		protocol = "https"
	}
	apiHost := strings.TrimSpace(host.APIHost)
	if apiHost == "" {
		apiHost = name
	}
	if strings.Contains(apiHost, "://") {
		return apiHost
	}
	return protocol + "://" + apiHost
}

type glabFile struct {
	Host      string
	Token     string
	User      string
	OAuth     bool
	ExpiresAt time.Time
	Hosts     map[string]glabHost
}

type glabHost struct {
	Token       string
	APIHost     string
	APIProtocol string
	User        string
	OAuth       bool
	ExpiresAt   time.Time
}

type prompter struct {
	reader *bufio.Reader
	in     io.Reader
	out    io.Writer
}

func newPrompter(in io.Reader, out io.Writer) prompter {
	return prompter{reader: bufio.NewReader(in), in: in, out: out}
}

func (p prompter) line(question, defaultValue string) (string, error) {
	fmt.Fprintf(p.out, "%s", question)
	if defaultValue != "" {
		fmt.Fprintf(p.out, " [%s]", defaultValue)
	}
	fmt.Fprint(p.out, ": ")

	answer, err := p.reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		answer = defaultValue
	}
	if errors.Is(err, io.EOF) && answer == "" {
		return "", io.EOF
	}
	return answer, nil
}

func (p prompter) secret(question string) (string, error) {
	if file, ok := p.in.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		fmt.Fprintf(p.out, "%s: ", question)
		value, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(p.out)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(value)), nil
	}
	return p.line(question, "")
}

func (p prompter) confirm(question string, defaultValue bool) (bool, error) {
	suffix := " [y/N]"
	if defaultValue {
		suffix = " [Y/n]"
	}
	for {
		fmt.Fprintf(p.out, "%s%s: ", question, suffix)
		answer, err := p.reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		answer = strings.ToLower(strings.TrimSpace(answer))
		switch answer {
		case "":
			if errors.Is(err, io.EOF) {
				return defaultValue, nil
			}
			return defaultValue, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		default:
			if errors.Is(err, io.EOF) {
				return false, io.EOF
			}
			fmt.Fprintln(p.out, "Please answer yes or no.")
		}
	}
}

func (p prompter) chooseCandidate(candidates []Candidate) *Candidate {
	if len(candidates) == 1 {
		candidate := candidates[0]
		fmt.Fprintf(p.out, "Found a glab token for %s in %s", candidate.Host, candidate.Source)
		if candidate.Username != "" {
			fmt.Fprintf(p.out, " (user %s)", candidate.Username)
		}
		fmt.Fprintln(p.out)
		ok, err := p.confirm("Use it?", true)
		if err != nil || !ok {
			return nil
		}
		return &candidate
	}

	fmt.Fprintln(p.out, "Found glab credentials for:")
	for i, candidate := range candidates {
		user := ""
		if candidate.Username != "" {
			user = " as " + candidate.Username
		}
		fmt.Fprintf(p.out, "  %d. %s%s\n", i+1, candidate.Host, user)
	}

	for {
		answer, err := p.line("Which host should I use? ('n' to enter a token manually)", "1")
		if err != nil {
			return nil
		}
		if strings.EqualFold(answer, "n") || strings.EqualFold(answer, "no") {
			return nil
		}
		number, err := strconv.Atoi(answer)
		if err != nil || number < 1 || number > len(candidates) {
			fmt.Fprintln(p.out, "Enter a number from the list, or 'n'.")
			continue
		}
		return &candidates[number-1]
	}
}
