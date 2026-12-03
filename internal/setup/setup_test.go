package setup

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b7r-dev/gitlab-todo-watch/internal/config"
)

func isolateDirs(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	xdg := filepath.Join(home, "xdg")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("GLAB_CONFIG_DIR", "")
	return xdg
}

func writeGlabConfig(t *testing.T, xdg, body string) string {
	t.Helper()
	path := filepath.Join(xdg, "glab-cli", "config.yml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDiscoverGlab(t *testing.T) {
	xdg := isolateDirs(t)
	path := writeGlabConfig(t, xdg, `host: gitlab.com
hosts:
  gitlab.com:
    api_protocol: https
    api_host: gitlab.com
    token: glpat-imported
    user: alice
`)

	candidates, notes := DiscoverGlab()
	if len(notes) != 0 {
		t.Fatalf("notes = %v", notes)
	}
	if len(candidates) != 1 {
		t.Fatalf("len(candidates) = %d, want 1", len(candidates))
	}
	candidate := candidates[0]
	if candidate.Host != "https://gitlab.com" {
		t.Errorf("Host = %q", candidate.Host)
	}
	if candidate.Token != "glpat-imported" {
		t.Errorf("Token = %q", candidate.Token)
	}
	if candidate.Username != "alice" {
		t.Errorf("Username = %q", candidate.Username)
	}
	if candidate.Source != path {
		t.Errorf("Source = %q, want %q", candidate.Source, path)
	}
}

func TestDiscoverGlabSelfHosted(t *testing.T) {
	xdg := isolateDirs(t)
	writeGlabConfig(t, xdg, `hosts:
  local:
    api_protocol: http
    api_host: gitlab.example.com:8080
    token: glpat-self
`)

	candidates, _ := DiscoverGlab()
	if len(candidates) != 1 {
		t.Fatalf("len(candidates) = %d, want 1", len(candidates))
	}
	if candidates[0].Host != "http://gitlab.example.com:8080" {
		t.Errorf("Host = %q", candidates[0].Host)
	}
}

func TestRunImportsGlabToken(t *testing.T) {
	xdg := isolateDirs(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/user" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer imported-token" {
			t.Errorf("Authorization = %q", got)
		}
		fmt.Fprint(w, `{"username":"tester"}`)
	}))
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	writeGlabConfig(t, xdg, fmt.Sprintf(`hosts:
  test:
    api_protocol: %s
    api_host: %s
    token: imported-token
    user: tester
`, parsed.Scheme, parsed.Host))

	var out bytes.Buffer
	cfg, err := Run(context.Background(), Options{
		In:  strings.NewReader("y\n"),
		Out: &out,
	})
	if err != nil {
		t.Fatalf("Run() error = %v\noutput:\n%s", err, out.String())
	}
	if cfg.Host != server.URL {
		t.Errorf("Host = %q, want %q", cfg.Host, server.URL)
	}
	if cfg.Token != "imported-token" {
		t.Errorf("Token = %q", cfg.Token)
	}
	if !strings.Contains(out.String(), "Authenticated as @tester") {
		t.Errorf("output missing authentication message:\n%s", out.String())
	}

	saved, err := config.Load()
	if err != nil {
		t.Fatalf("Load() after setup error = %v", err)
	}
	if saved.Token != "imported-token" {
		t.Errorf("saved token = %q", saved.Token)
	}
}

func TestRunManualToken(t *testing.T) {
	isolateDirs(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer manual-token" {
			t.Errorf("Authorization = %q", got)
		}
		fmt.Fprint(w, `{"username":"manual-user"}`)
	}))
	defer server.Close()

	var out bytes.Buffer
	input := strings.NewReader(server.URL + "\nmanual-token\n")
	cfg, err := Run(context.Background(), Options{
		In:  input,
		Out: &out,
	})
	if err != nil {
		t.Fatalf("Run() error = %v\noutput:\n%s", err, out.String())
	}
	if cfg.Host != server.URL || cfg.Token != "manual-token" {
		t.Errorf("cfg = %+v", cfg)
	}
	if !strings.Contains(out.String(), "Authenticated as @manual-user") {
		t.Errorf("output missing authentication message:\n%s", out.String())
	}
}

func TestRunRejectsEmptyToken(t *testing.T) {
	isolateDirs(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("API should not be called for an empty token")
	}))
	defer server.Close()

	var out bytes.Buffer
	// host, empty token, then EOF.
	input := strings.NewReader(server.URL + "\n\n")
	_, err := Run(context.Background(), Options{
		In:  input,
		Out: &out,
	})
	if err == nil {
		t.Fatalf("Run() = nil error, want failure\noutput:\n%s", out.String())
	}
}

func TestDiscoverGlabDoesNotPrintTokens(t *testing.T) {
	xdg := isolateDirs(t)
	writeGlabConfig(t, xdg, `hosts:
  gitlab.com:
    token: super-secret-token
`)
	candidates, _ := DiscoverGlab()
	if len(candidates) != 1 {
		t.Fatalf("len(candidates) = %d", len(candidates))
	}

	var out bytes.Buffer
	p := newPrompter(strings.NewReader(""), &out)
	p.chooseCandidate(candidates)
	if strings.Contains(out.String(), "super-secret-token") {
		t.Fatalf("prompt output leaked the token:\n%s", out.String())
	}
}

func TestDiscoverGlabNullTaggedOAuth(t *testing.T) {
	xdg := isolateDirs(t)
	writeGlabConfig(t, xdg, `host: gitlab.com
hosts:
  gitlab.com:
    api_protocol: https
    api_host: gitlab.com
    token: !!null oauth-access-token
    is_oauth2: "true"
    oauth2_refresh_token: "refresh-secret"
    oauth2_expiry_date: "2026-12-03T12:05:49-06:00"
    user: bweller
    container_registry_domains: gitlab.com,registry.gitlab.com
telemetry: true
`)

	candidates, notes := DiscoverGlab()
	if len(notes) != 0 {
		t.Fatalf("notes = %v", notes)
	}
	if len(candidates) != 1 {
		t.Fatalf("len(candidates) = %d, want 1", len(candidates))
	}
	candidate := candidates[0]
	if candidate.Host != "https://gitlab.com" {
		t.Errorf("Host = %q", candidate.Host)
	}
	if !candidate.OAuth {
		t.Error("OAuth = false, want true")
	}
	if candidate.Token != "" {
		t.Errorf("OAuth candidate token = %q, want empty", candidate.Token)
	}
	if candidate.ExpiresAt.IsZero() {
		t.Error("ExpiresAt is zero")
	}
	if candidate.Username != "bweller" {
		t.Errorf("Username = %q", candidate.Username)
	}
}

func TestDiscoverGlabNullTaggedPAT(t *testing.T) {
	xdg := isolateDirs(t)
	writeGlabConfig(t, xdg, `hosts:
  gitlab.com:
    token: !!null pat-token-value
    user: alice
`)
	candidates, _ := DiscoverGlab()
	if len(candidates) != 1 {
		t.Fatalf("len(candidates) = %d, want 1", len(candidates))
	}
	if candidates[0].Token != "pat-token-value" {
		t.Errorf("Token = %q, want pat-token-value", candidates[0].Token)
	}
	if candidates[0].OAuth {
		t.Error("OAuth = true, want false")
	}
}

func TestDiscoverGlabMissingTokenNote(t *testing.T) {
	cases := map[string]string{
		"null tag": `hosts:
  gitlab.com:
    token: !!null null
`,
		"plain null": `hosts:
  gitlab.com:
    token: null
`,
		"blank": `hosts:
  gitlab.com:
    token:
`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			xdg := isolateDirs(t)
			writeGlabConfig(t, xdg, body)
			candidates, notes := DiscoverGlab()
			if len(candidates) != 0 {
				t.Fatalf("len(candidates) = %d, want 0", len(candidates))
			}
			if len(notes) != 1 || !strings.Contains(notes[0], "OS keyring") {
				t.Fatalf("notes = %v, want keyring note", notes)
			}
		})
	}
}

func TestRunRequestsPATForOAuth(t *testing.T) {
	xdg := isolateDirs(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer manual-pat" {
			t.Errorf("Authorization = %q", got)
		}
		fmt.Fprint(w, `{"username":"pat-user"}`)
	}))
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	writeGlabConfig(t, xdg, fmt.Sprintf(`hosts:
  test:
    api_protocol: %s
    api_host: %s
    token: !!null oauth-access-token
    is_oauth2: "true"
    oauth2_refresh_token: refresh-secret
    oauth2_expiry_date: "2099-12-03T12:05:49-06:00"
    user: oauth-user
`, parsed.Scheme, parsed.Host))

	var out bytes.Buffer
	cfg, err := Run(context.Background(), Options{
		In:  strings.NewReader("manual-pat\n"),
		Out: &out,
	})
	if err != nil {
		t.Fatalf("Run() error = %v\noutput:\n%s", err, out.String())
	}
	if cfg.Host != server.URL || cfg.Token != "manual-pat" {
		t.Errorf("cfg = %+v", cfg)
	}

	output := out.String()
	for _, want := range []string{"OAuth", "personal access token", "/-/user_settings/personal_access_tokens", "read_api"} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}
	for _, secret := range []string{"oauth-access-token", "refresh-secret"} {
		if strings.Contains(output, secret) {
			t.Errorf("output leaked OAuth secret %q:\n%s", secret, output)
		}
	}
	if strings.Contains(output, "Use it?") {
		t.Errorf("OAuth token should not be offered for import:\n%s", output)
	}

	saved, err := config.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if saved.Token != "manual-pat" {
		t.Errorf("saved token = %q, want manual-pat", saved.Token)
	}
}

func TestRunPrefersPATOverOAuth(t *testing.T) {
	xdg := isolateDirs(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"username":"pat-user"}`)
	}))
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	writeGlabConfig(t, xdg, fmt.Sprintf(`hosts:
  gitlab.com:
    token: !!null oauth-access-token
    is_oauth2: "true"
  local:
    api_protocol: %s
    api_host: %s
    token: pat-token
    user: pat-user
`, parsed.Scheme, parsed.Host))

	var out bytes.Buffer
	cfg, err := Run(context.Background(), Options{
		In:  strings.NewReader("y\n"),
		Out: &out,
	})
	if err != nil {
		t.Fatalf("Run() error = %v\noutput:\n%s", err, out.String())
	}
	if cfg.Host != server.URL || cfg.Token != "pat-token" {
		t.Errorf("cfg = %+v", cfg)
	}
	if strings.Contains(out.String(), "won't reuse that session") {
		t.Errorf("OAuth host should not be mentioned when a PAT is available:\n%s", out.String())
	}
}
