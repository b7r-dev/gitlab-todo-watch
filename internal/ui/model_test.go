package ui

import (
	"fmt"
	"slices"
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

func loadTodos(t *testing.T, w, h int, todos []gitlab.Todo) Model {
	t.Helper()
	m := New(testClient(t), 0)
	m = updateModel(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return updateModel(t, m, listMsg{todos: todos, at: time.Now()})
}

func loadedModel(t *testing.T, w, h int) Model {
	return loadTodos(t, w, h, sampleTodos())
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
	for _, want := range []string{"shortcuts", "mark selected as done", "group by project", "quit"} {
		if !strings.Contains(view, want) {
			t.Errorf("help view missing %q", want)
		}
	}
	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.help {
		t.Error("help not dismissed by esc")
	}
}

func headerNames(rows []listRow) []string {
	var names []string
	for _, row := range rows {
		if row.header != "" {
			names = append(names, row.header)
		}
	}
	return names
}

func manyTodos(repos, perRepo int) []gitlab.Todo {
	now := time.Now().Add(-time.Hour)
	todos := make([]gitlab.Todo, 0, repos*perRepo)
	id := int64(1)
	for r := 0; r < repos; r++ {
		path := fmt.Sprintf("acme/repo-%02d", r)
		for i := 0; i < perRepo; i++ {
			todos = append(todos, gitlab.Todo{
				ID:         id,
				Project:    &gitlab.Project{PathWithNamespace: path},
				ActionName: "assigned",
				TargetType: "Issue",
				Target:     &gitlab.Target{IID: id, Title: fmt.Sprintf("todo %d", id)},
				CreatedAt:  &now,
			})
			id++
		}
	}
	return todos
}

func TestGroupingTogglesWithP(t *testing.T) {
	m := loadedModel(t, 120, 40)

	m = updateModel(t, m, runeKey("p"))
	if !m.grouped {
		t.Fatal("p did not enable grouping")
	}
	if len(m.visible) != 3 {
		t.Fatalf("visible = %d, want 3", len(m.visible))
	}
	if todo, ok := m.selected(); !ok || todo.ID != 1 {
		t.Errorf("selection was not preserved, got id %d", todo.ID)
	}

	rows := m.listRows()
	if got, want := headerNames(rows), []string{"group/other", "group/project", "group/third"}; !slices.Equal(got, want) {
		t.Errorf("group headers = %v, want %v", got, want)
	}
	for _, row := range rows {
		if row.header != "" && row.count == 0 {
			t.Errorf("header %q has no count", row.header)
		}
	}

	plain := ansi.Strip(m.View())
	for _, want := range []string{"group/other", "group/project", "group/third", "grouped", "Grouped by project"} {
		if !strings.Contains(plain, want) {
			t.Errorf("grouped view missing %q:\n%s", want, plain)
		}
	}
	if strings.Index(plain, "group/other") > strings.Index(plain, "group/project") {
		t.Errorf("groups are not alphabetical:\n%s", plain)
	}

	m = updateModel(t, m, runeKey("p"))
	if m.grouped {
		t.Fatal("p did not disable grouping")
	}
	if todo, ok := m.selected(); !ok || todo.ID != 1 {
		t.Errorf("selection was not preserved after ungrouping, got id %d", todo.ID)
	}
	if got := len(m.listRows()); got != 3 {
		t.Errorf("flat rows = %d, want 3", got)
	}
}

func TestGroupingBuckets(t *testing.T) {
	now := time.Now()
	todos := []gitlab.Todo{
		{
			ID:         1,
			Group:      &gitlab.Group{FullPath: "acme/team"},
			ActionName: "mentioned",
			TargetType: "Issue",
			Target:     &gitlab.Target{IID: 5, Title: "Group-level"},
			CreatedAt:  &now,
		},
		{
			ID:         2,
			ActionName: "assigned",
			TargetType: "Issue",
			Target:     &gitlab.Target{IID: 6, Title: "No project"},
			CreatedAt:  &now,
		},
		{
			ID:         3,
			Project:    &gitlab.Project{PathWithNamespace: "acme/app"},
			ActionName: "assigned",
			TargetType: "MergeRequest",
			Target:     &gitlab.Target{IID: 7, Title: "App"},
			CreatedAt:  &now,
		},
	}

	m := loadTodos(t, 120, 40, todos)
	m = updateModel(t, m, runeKey("p"))

	if got, want := headerNames(m.listRows()), []string{"acme/app", "acme/team", "Other"}; !slices.Equal(got, want) {
		t.Errorf("group headers = %v, want %v", got, want)
	}
}

func TestGroupedNavigationSkipsHeaders(t *testing.T) {
	m := loadedModel(t, 120, 40)

	m = updateModel(t, m, runeKey("j"))
	if todo, ok := m.selected(); !ok || todo.ID != 2 {
		t.Fatalf("selection after j = %d, want 2", todo.ID)
	}
	m = updateModel(t, m, runeKey("p"))
	if todo, ok := m.selected(); !ok || todo.ID != 2 {
		t.Fatalf("selection after grouping = %d, want 2", todo.ID)
	}

	// Grouped display order is group/other(2), group/project(1), group/third(3).
	// j moves to the next to-do in display order, never onto a header.
	m = updateModel(t, m, runeKey("j"))
	if todo, ok := m.selected(); !ok || todo.ID != 1 {
		t.Errorf("selection after grouped j = %d, want 1", todo.ID)
	}
	m = updateModel(t, m, runeKey("j"))
	if todo, ok := m.selected(); !ok || todo.ID != 3 {
		t.Errorf("selection after second grouped j = %d, want 3", todo.ID)
	}
	m = updateModel(t, m, runeKey("k"))
	if todo, ok := m.selected(); !ok || todo.ID != 1 {
		t.Errorf("selection after grouped k = %d, want 1", todo.ID)
	}

	// G jumps to the last to-do in grouped display order, g to the first.
	m = updateModel(t, m, runeKey("G"))
	if todo, ok := m.selected(); !ok || todo.ID != 3 {
		t.Errorf("selection after grouped G = %d, want 3", todo.ID)
	}
	m = updateModel(t, m, runeKey("g"))
	if todo, ok := m.selected(); !ok || todo.ID != 2 {
		t.Errorf("selection after grouped g = %d, want 2", todo.ID)
	}
	if m.cursor != 0 {
		t.Errorf("cursor after g = %d, want 0", m.cursor)
	}
	if m.offset != 0 {
		t.Errorf("offset after g = %d, want 0", m.offset)
	}
}

func TestGroupedScrollingKeepsHeader(t *testing.T) {
	m := loadTodos(t, 80, 12, manyTodos(6, 2))
	m = updateModel(t, m, runeKey("p"))

	if got := len(m.listRows()); got != 18 {
		t.Fatalf("rows = %d, want 18", got)
	}
	m = updateModel(t, m, runeKey("G"))
	if m.offset == 0 {
		t.Fatal("long grouped list did not scroll")
	}
	m = updateModel(t, m, runeKey("g"))
	if m.offset != 0 {
		t.Errorf("offset after g = %d, want 0", m.offset)
	}
}

func TestGroupingWithFilter(t *testing.T) {
	m := loadedModel(t, 120, 40)
	m = updateModel(t, m, runeKey("p"))
	m = updateModel(t, m, runeKey("/"))
	m = updateModel(t, m, runeKey("fix"))

	if got := len(m.visible); got != 1 {
		t.Fatalf("visible after filter = %d, want 1", got)
	}
	if got, want := headerNames(m.listRows()), []string{"group/project"}; !slices.Equal(got, want) {
		t.Errorf("filtered group headers = %v, want %v", got, want)
	}
	if plain := ansi.Strip(m.View()); strings.Contains(plain, "group/other") {
		t.Errorf("empty groups are still shown:\n%s", plain)
	}

	// Clearing the filter brings every group back.
	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if got := len(m.visible); got != 3 {
		t.Errorf("visible after clearing filter = %d, want 3", got)
	}
	if !m.grouped {
		t.Error("clearing the filter turned grouping off")
	}
}

func TestGroupedViewDimensions(t *testing.T) {
	sizes := []struct{ w, h int }{
		{120, 40}, {100, 30}, {80, 24}, {60, 20}, {50, 20}, {32, 12},
	}
	for _, size := range sizes {
		m := loadedModel(t, size.w, size.h)
		m = updateModel(t, m, runeKey("p"))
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

func TestWrapTitle(t *testing.T) {
	lines := wrapTitle("Add pagination to the users endpoint and document the new query parameters", 20, maxTitleLines)
	if len(lines) != maxTitleLines {
		t.Fatalf("wrapped lines = %d, want %d: %v", len(lines), maxTitleLines, lines)
	}
	for _, line := range lines {
		if w := lipgloss.Width(line); w > 20 {
			t.Errorf("line %q is %d cells, want <= 20", line, w)
		}
	}
	if !strings.HasSuffix(lines[len(lines)-1], "…") {
		t.Errorf("capped title does not end with an ellipsis: %q", lines[len(lines)-1])
	}

	short := wrapTitle("Fix the bug", 20, maxTitleLines)
	if len(short) != 1 || short[0] != "Fix the bug" {
		t.Errorf("short title = %v, want one unmodified line", short)
	}

	for _, line := range wrapTitle("supercalifragilisticexpialidocious", 10, maxTitleLines) {
		if w := lipgloss.Width(line); w > 10 {
			t.Errorf("long word line %q is %d cells, want <= 10", line, w)
		}
	}
}

func longTodo() gitlab.Todo {
	now := time.Now()
	return gitlab.Todo{
		ID:         1,
		Project:    &gitlab.Project{PathWithNamespace: "acme/widgets"},
		Author:     &gitlab.User{Username: "alice"},
		ActionName: "assigned",
		TargetType: "MergeRequest",
		Target: &gitlab.Target{
			IID:   12,
			Title: "Fix the widget alignment on narrow screens and add a regression test for the responsive grid",
		},
		CreatedAt: &now,
	}
}

func TestLongTitleWrapsInList(t *testing.T) {
	m := loadTodos(t, 60, 24, []gitlab.Todo{longTodo()})
	lines := m.renderListRow(m.listRows()[0])
	if len(lines) != maxTitleLines {
		t.Fatalf("rendered lines = %d, want %d", len(lines), maxTitleLines)
	}
	for _, line := range lines {
		if w := lipgloss.Width(line); w > 60 {
			t.Errorf("line is %d cells, want <= 60: %q", w, ansi.Strip(line))
		}
	}
	plain := ansi.Strip(strings.Join(lines, "\n"))
	for _, want := range []string{
		"Fix the widget alignment on",
		"narrow screens and add a",
		"regression test for the",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("wrapped list missing %q:\n%s", want, plain)
		}
	}
	if last := strings.TrimRight(ansi.Strip(lines[len(lines)-1]), " "); !strings.HasSuffix(last, "…") {
		t.Errorf("wrapped list should be capped with an ellipsis, got %q", last)
	}
}

func TestLongTitleWrapsInDetail(t *testing.T) {
	m := loadTodos(t, 60, 24, []gitlab.Todo{longTodo()})
	if got := len(m.detailTitleLines()); got != 2 {
		t.Fatalf("detail title lines = %d, want 2", got)
	}
	plain := ansi.Strip(m.View())
	if !strings.Contains(plain, "regression test for the responsive grid") {
		t.Errorf("detail title did not wrap:\n%s", plain)
	}
	if got, want := len(strings.Split(m.View(), "\n")), 24; got != want {
		t.Errorf("view has %d lines, want %d", got, want)
	}
}

func TestWrappedRowsScrollIntoView(t *testing.T) {
	todos := manyTodos(4, 3)
	for i := range todos {
		todos[i].Target.Title = "A deliberately long title that needs to wrap across several lines in a narrow terminal"
	}
	m := loadTodos(t, 60, 12, todos)
	m = updateModel(t, m, runeKey("p"))
	m = updateModel(t, m, runeKey("G"))

	rows := m.listRows()
	cursorRow := cursorRowIndex(rows, m.cursor)
	height := m.rowHeight(rows[cursorRow])
	if height > m.listHeight() {
		t.Skipf("selected row is %d lines, taller than the %d-line list", height, m.listHeight())
	}
	if m.offset > cursorRow || cursorRow+height > m.offset+m.listHeight() {
		t.Errorf("selected row (line %d, height %d) is outside viewport [%d,%d)",
			cursorRow, height, m.offset, m.offset+m.listHeight())
	}
}

func TestWrappedTitleViewDimensions(t *testing.T) {
	todos := sampleTodos()
	todos[0].Target.Title = strings.TrimSpace(strings.Repeat("long title words ", 8))

	sizes := []struct{ w, h int }{
		{120, 40}, {100, 30}, {80, 24}, {60, 20}, {50, 20}, {32, 12},
	}
	for _, grouped := range []bool{false, true} {
		for _, size := range sizes {
			m := loadTodos(t, size.w, size.h, todos)
			if grouped {
				m = updateModel(t, m, runeKey("p"))
			}
			lines := strings.Split(m.View(), "\n")
			if len(lines) != size.h {
				t.Errorf("grouped=%v %dx%d: got %d lines, want %d",
					grouped, size.w, size.h, len(lines), size.h)
			}
			for i, line := range lines {
				if got := lipgloss.Width(line); got > size.w {
					t.Errorf("grouped=%v %dx%d line %d width = %d, want <= %d: %q",
						grouped, size.w, size.h, i, got, size.w, line)
				}
			}
		}
	}
}

func TestPageAccountsForWrappedRows(t *testing.T) {
	todos := manyTodos(1, 10)
	for i := range todos {
		todos[i].Target.Title = strings.TrimSpace(strings.Repeat("word ", 12))
	}
	m := loadTodos(t, 60, 12, todos)
	if got := m.listHeight(); got != 9 {
		t.Fatalf("listHeight = %d, want 9", got)
	}
	if got := m.rowHeight(m.listRows()[0]); got != 2 {
		t.Fatalf("row height = %d, want 2", got)
	}

	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyPgDown})
	if m.cursor == 0 {
		t.Fatal("pgdown did not move")
	}
	if m.cursor >= m.listHeight() {
		t.Errorf("pgdown moved %d items, want fewer than the %d-line viewport", m.cursor, m.listHeight())
	}

	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyPgUp})
	if m.cursor != 0 {
		t.Errorf("pgup returned to %d, want 0", m.cursor)
	}
}
