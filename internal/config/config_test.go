package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeHost(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "https://gitlab.com"},
		{"gitlab.com", "https://gitlab.com"},
		{"https://gitlab.com/", "https://gitlab.com"},
		{"https://gitlab.com/api/v4", "https://gitlab.com"},
		{"https://gitlab.com/api/v4/", "https://gitlab.com"},
		{"http://example.com:8080/gitlab/api/v4/", "http://example.com:8080/gitlab"},
	}
	for _, tc := range cases {
		got, err := NormalizeHost(tc.in)
		if err != nil {
			t.Errorf("NormalizeHost(%q) error = %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeHost(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{"ftp://gitlab.com", "https://", "https://gitlab.com?x=1", "https://gitlab.com#frag"}
	for _, in := range invalid {
		if _, err := NormalizeHost(in); err == nil {
			t.Errorf("NormalizeHost(%q) = nil error, want failure", in)
		}
	}
}

func TestSaveAndLoad(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)

	path, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(xdg, "gitlab-todo-watch", "config.json")
	if path != wantPath {
		t.Fatalf("Path() = %q, want %q", path, wantPath)
	}

	if _, err := Load(); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Load() before save error = %v, want ErrNotConfigured", err)
	}

	savedPath, err := Save(Config{Host: "gitlab.com/", Token: "  secret  "})
	if err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if savedPath != wantPath {
		t.Errorf("Save() path = %q, want %q", savedPath, wantPath)
	}

	info, err := os.Stat(savedPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("config mode = %o, want 600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(filepath.Dir(savedPath))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Errorf("config dir mode = %o, want 700", dirInfo.Mode().Perm())
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Host != "https://gitlab.com" {
		t.Errorf("Host = %q", cfg.Host)
	}
	if cfg.Token != "secret" {
		t.Errorf("Token = %q", cfg.Token)
	}
}

func TestLoadRejectsBadConfig(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	path := filepath.Join(xdg, "gitlab-todo-watch", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	cases := []string{
		"{not json",
		`{"host": "https://gitlab.com"}`,
		`{"host": "https://gitlab.com", "token": "x", "extra": true}`,
		`{"host": "ftp://gitlab.com", "token": "x"}`,
	}
	for _, data := range cases {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(); err == nil {
			t.Errorf("Load() with %q = nil error, want failure", data)
		}
	}
}

func TestSaveRejectsEmptyToken(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, err := Save(Config{Host: "https://gitlab.com"}); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("Save() error = %v, want token error", err)
	}
}
