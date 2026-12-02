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
