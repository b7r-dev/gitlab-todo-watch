package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, server *httptest.Server, opts Options) *Client {
	t.Helper()
	client, err := New(server.URL, "secret", opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	client.SetHTTPClient(server.Client())
	return client
}

func requireAuth(t *testing.T, r *http.Request) {
	t.Helper()
	if got := r.Header.Get("Authorization"); got != "Bearer secret" {
		t.Errorf("Authorization = %q, want Bearer secret", got)
	}
}

func TestCurrentUser(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r)
		if r.URL.Path != "/api/v4/user" {
			t.Errorf("path = %q", r.URL.Path)
		}
		fmt.Fprint(w, `{"id":1,"username":"alice","name":"Alice"}`)
	}))
	defer server.Close()

	client := testClient(t, server, Options{})
	user, err := client.CurrentUser(context.Background())
	if err != nil {
		t.Fatalf("CurrentUser() error = %v", err)
	}
	if user.Username != "alice" {
		t.Errorf("Username = %q", user.Username)
	}
	if err := client.Check(context.Background()); err != nil {
		t.Errorf("Check() error = %v", err)
	}
}

func TestListPagination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r)
		if r.URL.Path != "/api/v4/todos" {
			t.Errorf("path = %q", r.URL.Path)
		}
		query := r.URL.Query()
		if got := query.Get("state"); got != "pending" {
			t.Errorf("state = %q, want pending", got)
		}
		if got := query.Get("per_page"); got != "2" {
			t.Errorf("per_page = %q, want 2", got)
		}

		switch query.Get("page") {
		case "1":
			w.Header().Set("X-Total-Pages", "3")
			w.Header().Set("X-Next-Page", "2")
			fmt.Fprint(w, `[
				{"id":1,"action_name":"assigned","target_type":"Issue","project":{"path_with_namespace":"g/p"},"target":{"iid":1,"title":"one"},"created_at":"2026-01-02T03:04:05Z"},
				{"id":2,"action_name":"mentioned","target_type":"Issue","project":{"path_with_namespace":"g/p"},"target":{"iid":2,"title":"two"}}
			]`)
		case "2":
			fmt.Fprint(w, `[
				{"id":3,"action_name":"assigned","target_type":"Issue","target":{"iid":3,"title":"three"}},
				{"id":4,"action_name":"assigned","target_type":"Issue","target":{"iid":4,"title":"four"}}
			]`)
		case "3":
			fmt.Fprint(w, `[
				{"id":5,"action_name":"assigned","target_type":"Issue","target":{"iid":5,"title":"five"}}
			]`)
		default:
			t.Errorf("unexpected page %q", query.Get("page"))
		}
	}))
	defer server.Close()

	client := testClient(t, server, Options{State: "pending", PerPage: 2})
	todos, err := client.List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(todos) != 5 {
		t.Fatalf("len(todos) = %d, want 5", len(todos))
	}
	for i, want := range []int64{1, 2, 3, 4, 5} {
		if todos[i].ID != want {
			t.Errorf("todos[%d].ID = %d, want %d", i, todos[i].ID, want)
		}
	}
	if todos[0].Title() != "one" {
		t.Errorf("Title() = %q", todos[0].Title())
	}
	if todos[0].Ref() != "g/p#1" {
		t.Errorf("Ref() = %q", todos[0].Ref())
	}
	if todos[0].ShortRef() != "#1" {
		t.Errorf("ShortRef() = %q", todos[0].ShortRef())
	}
	if todos[0].Age(time.Date(2026, 1, 2, 4, 4, 5, 0, time.UTC)) != "1h" {
		t.Errorf("Age() = %q", todos[0].Age(time.Date(2026, 1, 2, 4, 4, 5, 0, time.UTC)))
	}
}

func TestListAllOmitsState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r)
		if _, ok := r.URL.Query()["state"]; ok {
			t.Errorf("state query = %q, want omitted", r.URL.Query().Get("state"))
		}
		fmt.Fprint(w, `[]`)
	}))
	defer server.Close()

	client := testClient(t, server, Options{State: "all", Action: "assigned", Type: "Issue"})
	if _, err := client.List(context.Background()); err != nil {
		t.Fatalf("List() error = %v", err)
	}
}

func TestAuthErrorGetsSetupHint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"message":"401 Unauthorized"}`)
	}))
	defer server.Close()

	client := testClient(t, server, Options{})
	_, err := client.List(context.Background())
	var setupErr *SetupError
	if !errors.As(err, &setupErr) {
		t.Fatalf("List() error = %v, want *SetupError", err)
	}
	if !strings.Contains(setupErr.Hint, "--setup") {
		t.Errorf("Hint = %q", setupErr.Hint)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnauthorized {
		t.Errorf("underlying error = %v, want 401 APIError", err)
	}
}

func TestServerErrorIsNotAuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"message":"something broke"}`)
	}))
	defer server.Close()

	client := testClient(t, server, Options{})
	_, err := client.List(context.Background())
	var setupErr *SetupError
	if errors.As(err, &setupErr) {
		t.Fatalf("List() error = %v, should not be SetupError", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusInternalServerError {
		t.Fatalf("List() error = %v, want 500 APIError", err)
	}
}

func TestMarkDone(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r)
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		if r.URL.Path != "/api/v4/todos/42/mark_as_done" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := testClient(t, server, Options{})
	if err := client.MarkDone(context.Background(), 42); err != nil {
		t.Fatalf("MarkDone() error = %v", err)
	}
}

func TestNewRejectsEmptyToken(t *testing.T) {
	if _, err := New("https://gitlab.com", "  ", Options{}); err == nil {
		t.Fatal("New() = nil error, want failure")
	}
}

func TestHumanAge(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{30 * time.Second, "now"},
		{5 * time.Minute, "5m"},
		{3 * time.Hour, "3h"},
		{2 * 24 * time.Hour, "2d"},
		{3 * 7 * 24 * time.Hour, "3w"},
		{2 * 30 * 24 * time.Hour, "2mo"},
		{2 * 365 * 24 * time.Hour, "2y"},
	}
	for _, tc := range cases {
		if got := HumanAge(tc.d); got != tc.want {
			t.Errorf("HumanAge(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}
