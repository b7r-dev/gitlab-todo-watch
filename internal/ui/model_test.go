package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/b7r-dev/gitlab-todo-watch/internal/gitlab"
)

func testClient(t *testing.T) *gitlab.Client {
	t.Helper()
	client, err := gitlab.New("https://gitlab.com", "test-token", gitlab.Options{})
	if err != nil {
		t.Fatalf("new test client: %v", err)
	}
	return client
}

func sampleTodos() []gitlab.Todo {
	now := time.Now().Add(-2 * time.Hour)
	return []gitlab.Todo{
		{
			ID:         1,
			Project:    &gitlab.Project{PathWithNamespace: "group/project"},
			Author:     &gitlab.User{Username: "alice"},
			ActionName: "assigned",
			TargetType: "MergeRequest",
			Target: &gitlab.Target{
				IID:         7,
				Title:       "Fix the bug",
				Description: "A description",
				WebURL:      "https://gitlab.com/group/project/-/merge_requests/7",
			},
			CreatedAt: &now,
		},
		{
			ID:         2,
			Project:    &gitlab.Project{PathWithNamespace: "group/other"},
			ActionName: "review_requested",
			TargetType: "Issue",
			Target:     &gitlab.Target{IID: 9, Title: "Add a feature"},
			CreatedAt:  &now,
		},
		{
			ID:         3,
			Project:    &gitlab.Project{PathWithNamespace: "group/third"},
			ActionName: "build_failed",
			TargetType: "MergeRequest",
			Target:     &gitlab.Target{IID: 11, Title: "Refactor everything"},
			CreatedAt:  &now,
		},
	}
}

func loadedModel(t *testing.T, w, h int) Model {
	m := New(testClient(t), 0)
	m = updateModel(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	m = updateModel(t, m, listMsg{todos: sampleTodos(), at: time.Now()})
	return m
}

func updateModel(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	next, _ := m.Update(msg)
	mm, ok := next.(Model)
	if !ok {
		t.Fatalf("Update returned %T, want Model", next)
	}
	return mm
}

func runeKey(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestListLoadsAndNavigates(t *testing.T) {
	m := loadedModel(t, 120, 40)
	if got := len(m.visible); got != 3 {
		t.Fatalf("visible = %d, want 3", got)
	}

	m = updateModel(t, m, runeKey("j"))
	if m.cursor != 1 {
		t.Errorf("cursor after j = %d, want 1", m.cursor)
	}
	m = updateModel(t, m, runeKey("G"))
	if m.cursor != 2 {
		t.Errorf("cursor after G = %d, want 2", m.cursor)
	}
	m = updateModel(t, m, runeKey("g"))
	if m.cursor != 0 {
		t.Errorf("cursor after g = %d, want 0", m.cursor)
	}
}

func TestFilterAndClear(t *testing.T) {
	m := loadedModel(t, 120, 40)

	m = updateModel(t, m, runeKey("/"))
	if !m.filterMode {
		t.Fatal("filter mode not enabled")
	}
	m = updateModel(t, m, runeKey("fix"))

	if got := len(m.visible); got != 1 {
		t.Fatalf("visible after filter = %d, want 1", got)
	}
	if got := m.visible[0].Title(); got != "Fix the bug" {
		t.Errorf("filtered title = %q", got)
	}

	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.filterMode {
		t.Error("filter mode still enabled after enter")
	}

	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.filter != "" || len(m.visible) != 3 {
		t.Errorf("filter = %q, visible = %d after esc", m.filter, len(m.visible))
	}
}

func TestConfirmAndRemove(t *testing.T) {
	m := loadedModel(t, 120, 40)

	m = updateModel(t, m, runeKey("d"))
	if !m.confirming {
		t.Fatal("confirmation not shown")
	}
	m = updateModel(t, m, runeKey("n"))
	if m.confirming {
		t.Fatal("confirmation still shown after n")
	}

	m = updateModel(t, m, doneMsg{id: 1, title: "Fix the bug"})
	if got := len(m.visible); got != 2 {
		t.Fatalf("visible after done = %d, want 2", got)
	}
	if got := len(m.todos); got != 2 {
		t.Fatalf("todos after done = %d, want 2", got)
	}
	for _, todo := range m.visible {
		if todo.ID == 1 {
			t.Error("removed todo is still visible")
		}
	}
	if !strings.Contains(m.notice, "Marked done") {
		t.Errorf("notice = %q", m.notice)
	}
}

func TestEnterOpensDetailModal(t *testing.T) {
	m := loadedModel(t, 100, 30)

	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.modalOpen {
		t.Fatal("enter did not open the detail modal")
	}
	view := m.View()
	plainView := ansi.Strip(view)
	for _, want := range []string{"Fix the bug", "A description", "group/project!7", "esc close"} {
		if !strings.Contains(plainView, want) {
			t.Errorf("modal missing %q:\n%s", want, view)
		}
	}
	if got, want := len(strings.Split(view, "\n")), 30; got != want {
		t.Errorf("modal view has %d lines, want %d", got, want)
	}

	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.modalOpen {
		t.Fatal("esc did not close the detail modal")
	}
}

func TestModalScrolls(t *testing.T) {
	todos := sampleTodos()
	todos[0].Target.Description = strings.Repeat("This is a long description line.\n\n", 40)

	m := New(testClient(t), 0)
	m = updateModel(t, m, tea.WindowSizeMsg{Width: 80, Height: 20})
	m = updateModel(t, m, listMsg{todos: todos, at: time.Now()})
	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyEnter})

	if maxScroll := m.modalMaxScroll(); maxScroll == 0 {
		t.Fatal("long modal content has no scroll range")
	}
	if view := ansi.Strip(m.View()); !strings.Contains(view, "esc close") {
		t.Fatalf("modal footer is not visible with long content:\n%s", view)
	}
	m = updateModel(t, m, runeKey("G"))
	if m.modalScroll != m.modalMaxScroll() {
		t.Errorf("modalScroll = %d, want %d", m.modalScroll, m.modalMaxScroll())
	}
	m = updateModel(t, m, runeKey("g"))
	if m.modalScroll != 0 {
		t.Errorf("modalScroll = %d after g, want 0", m.modalScroll)
	}
}

func TestModalBrowserKey(t *testing.T) {
	m := loadedModel(t, 100, 30)
	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	m = updateModel(t, m, runeKey("o"))
	if m.modalOpen {
		t.Error("o should close the modal before opening the browser")
	}
	if !strings.Contains(m.notice, "Opening https://") {
		t.Errorf("notice = %q", m.notice)
	}
}

func TestViewDimensions(t *testing.T) {
	sizes := []struct{ w, h int }{
		{120, 40}, {100, 30}, {80, 24}, {60, 20}, {50, 20}, {32, 12},
	}
	for _, size := range sizes {
		m := loadedModel(t, size.w, size.h)
		lines := strings.Split(m.View(), "\n")
		if len(lines) != size.h {
			t.Errorf("%dx%d: got %d lines, want %d", size.w, size.h, len(lines), size.h)
		}
		for i, line := range lines {
			if got := lipgloss.Width(line); got > size.w {
				t.Errorf("%dx%d line %d width = %d, want <= %d: %q",
					size.w, size.h, i, got, size.w, line)
			}
		}
	}
}

func TestEmptyAndErrorViews(t *testing.T) {
	m := New(testClient(t), 0)
	m = updateModel(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updateModel(t, m, listMsg{todos: nil, at: time.Now()})
	if view := m.View(); !strings.Contains(view, "Inbox zero") {
		t.Errorf("empty view missing Inbox zero:\n%s", view)
	}

	m = updateModel(t, m, checkedMsg{err: &gitlab.SetupError{Summary: "GitLab rejected the configured token", Hint: "Run gitlab-todo-watch --setup."}})
	view := m.View()
	if !strings.Contains(view, "rejected") || !strings.Contains(view, "--setup") {
		t.Errorf("error view missing details:\n%s", view)
	}
}

func TestHelpView(t *testing.T) {
	m := loadedModel(t, 100, 30)
	m = updateModel(t, m, runeKey("?"))
	if !m.help {
		t.Fatal("help not enabled")
	}
	view := m.View()
	for _, want := range []string{"shortcuts", "mark selected as done", "quit"} {
		if !strings.Contains(view, want) {
			t.Errorf("help view missing %q", want)
		}
	}
	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.help {
		t.Error("help not dismissed by esc")
	}
}
