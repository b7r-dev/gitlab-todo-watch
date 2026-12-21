package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/b7r-dev/gitlab-todo-watch/internal/gitlab"
)

type checkedMsg struct {
	err error
}

type listMsg struct {
	todos []gitlab.Todo
	err   error
	at    time.Time
}

type doneMsg struct {
	id    int64
	title string
	err   error
}

type openedMsg struct {
	err error
}

type tickMsg time.Time
type spinnerTickMsg time.Time

// Model is the Bubble Tea model for the to-do watcher.
type Model struct {
	client   *gitlab.Client
	interval time.Duration

	width  int
	height int

	todos   []gitlab.Todo
	visible []gitlab.Todo
	cursor  int
	offset  int

	loading     bool
	fatal       *gitlab.SetupError
	listErr     error
	notice      string
	lastRefresh time.Time
	now         time.Time

	filter     string
	filterMode bool
	grouped    bool
	confirming bool
	help       bool
	spinner    int

	modalOpen   bool
	modalScroll int
	modalTodoID int64
	modalWidth  int
	modalLines  []string
}

// New creates the initial model. The first render shows a loading state,
// then Init checks GitLab and fetches the list.
func New(client *gitlab.Client, interval time.Duration) Model {
	if interval < 0 {
		interval = 0
	}
	return Model{
		client:   client,
		interval: interval,
		loading:  true,
		now:      time.Now(),
	}
}

// Client exposes the underlying client (mainly for tests).
func (m Model) Client() *gitlab.Client { return m.client }

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.checkCmd(), tickCmd(), spinnerTickCmd())
}

func (m Model) checkCmd() tea.Cmd {
	client := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()

		if err := client.Check(ctx); err != nil {
			return checkedMsg{err: err}
		}
		todos, err := client.List(ctx)
		return listMsg{todos: todos, err: err, at: time.Now()}
	}
}

func (m Model) loadCmd() tea.Cmd {
	client := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()

		todos, err := client.List(ctx)
		return listMsg{todos: todos, err: err, at: time.Now()}
	}
}

func (m Model) doneCmd(t gitlab.Todo) tea.Cmd {
	client := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		err := client.MarkDone(ctx, t.ID)
		return doneMsg{id: t.ID, title: t.Title(), err: err}
	}
}

func openCmd(url string) tea.Cmd {
	return func() tea.Msg {
		return openedMsg{err: openInBrowser(url)}
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(30*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func spinnerTickCmd() tea.Cmd {
	return tea.Tick(110*time.Millisecond, func(t time.Time) tea.Msg { return spinnerTickMsg(t) })
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.clampOffset()
		if m.modalOpen {
			m.buildModal()
		}

	case spinnerTickMsg:
		if m.loading {
			m.spinner++
			return m, spinnerTickCmd()
		}

	case tickMsg:
		m.now = msgTime(msg)
		cmds := []tea.Cmd{tickCmd()}
		if m.shouldAutoRefresh() {
			m.loading = true
			m.notice = ""
			cmds = append(cmds, m.loadCmd(), spinnerTickCmd())
		}
		return m, tea.Batch(cmds...)

	case checkedMsg:
		m.loading = false
		if msg.err != nil {
			var checkErr *gitlab.SetupError
			if errors.As(msg.err, &checkErr) {
				m.fatal = checkErr
			} else {
				m.listErr = msg.err
			}
		}

	case listMsg:
		m.loading = false
		m.lastRefresh = msg.at
		m.now = msg.at
		if msg.err != nil {
			var setupErr *gitlab.SetupError
			if errors.As(msg.err, &setupErr) {
				m.fatal = setupErr
				return m, nil
			}
			m.listErr = msg.err
			return m, nil
		}
		m.listErr = nil
		m.todos = msg.todos
		m.applyFilter(true)
		if m.modalOpen {
			if todo, ok := m.selected(); !ok || todo.ID != m.modalTodoID {
				m.modalOpen = false
			} else {
				m.buildModal()
			}
		}

	case doneMsg:
		if msg.err != nil {
			m.notice = "Could not mark done: " + firstLine(msg.err.Error())
			return m, nil
		}
		if m.modalOpen && m.modalTodoID == msg.id {
			m.modalOpen = false
		}
		m.removeTodo(msg.id)
		m.notice = "Marked done · " + truncatePlain(msg.title, 48)

	case openedMsg:
		if msg.err != nil {
			m.notice = "Could not open browser: " + firstLine(msg.err.Error())
		}

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if key == "ctrl+c" {
		return m, tea.Quit
	}

	if m.help {
		if key == "?" || key == "esc" || key == "q" {
			m.help = false
		}
		return m, nil
	}

	if m.confirming {
		switch key {
		case "y", "Y", "enter":
			m.confirming = false
			if t, ok := m.selected(); ok {
				m.notice = "Marking done…"
				return m, m.doneCmd(t)
			}
		case "n", "N", "esc", "q":
			m.confirming = false
		}
		return m, nil
	}

	if m.fatal != nil {
		switch key {
		case "q":
			return m, tea.Quit
		case "r":
			if !m.loading {
				m.loading = true
				m.fatal = nil
				m.listErr = nil
				m.notice = ""
				return m, tea.Batch(m.checkCmd(), spinnerTickCmd())
			}
		}
		return m, nil
	}

	if m.modalOpen {
		return m.handleModalKey(msg)
	}

	if m.filterMode {
		return m.handleFilterKey(msg), nil
	}

	switch key {
	case "q":
		return m, tea.Quit
	case "?":
		m.help = true
	case "/":
		m.filterMode = true
	case "p":
		m.toggleGrouping()
	case "esc":
		if m.filter != "" {
			m.filter = ""
			m.applyFilter(false)
			m.notice = ""
		}
	case "r":
		if !m.loading {
			m.loading = true
			m.notice = ""
			return m, tea.Batch(m.loadCmd(), spinnerTickCmd())
		}
	case "d":
		if t, ok := m.selected(); ok {
			if t.State == "done" {
				m.notice = "That item is already done"
			} else {
				m.confirming = true
			}
		}
	case "enter":
		m.openModal()
	case "o":
		if t, ok := m.selected(); ok {
			if url := todoURL(t); url != "" {
				m.notice = "Opening " + url
				return m, openCmd(url)
			}
			m.notice = "This to-do has no web URL"
		}
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "pgdown", "ctrl+d":
		m.page(1)
	case "pgup", "ctrl+u":
		m.page(-1)
	case "g", "home":
		m.cursor = 0
		m.clampOffset()
	case "G", "end":
		if len(m.visible) > 0 {
			m.cursor = len(m.visible) - 1
			m.clampOffset()
		}
	}

	return m, nil
}

func (m Model) handleFilterKey(msg tea.KeyMsg) Model {
	if msg.String() == "ctrl+u" {
		m.filter = ""
		m.applyFilter(true)
		return m
	}

	switch msg.Type {
	case tea.KeyEnter:
		m.filterMode = false
	case tea.KeyEsc:
		m.filter = ""
		m.filterMode = false
		m.applyFilter(false)
	case tea.KeyBackspace:
		runes := []rune(m.filter)
		if len(runes) > 0 {
			m.filter = string(runes[:len(runes)-1])
			m.applyFilter(true)
		}
	case tea.KeyDelete:
		m.filter = ""
		m.applyFilter(true)
	case tea.KeySpace:
		m.filter += " "
		m.applyFilter(true)
	case tea.KeyRunes:
		m.filter += string(msg.Runes)
		m.applyFilter(true)
	case tea.KeyUp:
		m.move(-1)
	case tea.KeyDown:
		m.move(1)
	}
	return m
}

func (m *Model) move(delta int) {
	if len(m.visible) == 0 {
		return
	}
	m.cursor += delta
	m.cursor = min(max(m.cursor, 0), len(m.visible)-1)
	m.clampOffset()
}

// page moves the selection by roughly one viewport of rendered lines,
// accounting for titles that wrap.
func (m *Model) page(direction int) {
	if len(m.visible) == 0 || direction == 0 {
		return
	}
	rows := m.listRows()
	cur := cursorRowIndex(rows, m.cursor)
	target := cur
	used := 0
	for step := 1; ; step++ {
		i := cur + direction*step
		if i < 0 || i >= len(rows) {
			break
		}
		used += m.rowHeight(rows[i])
		if used > m.listHeight() {
			break
		}
		target = i
	}
	// Land on a to-do, never on a group header.
	for target != cur && rows[target].header != "" {
		target -= direction
	}
	if target != cur && rows[target].index >= 0 {
		m.cursor = rows[target].index
	}
	m.clampOffset()
}

func (m *Model) clampOffset() {
	h := m.listHeight()
	if len(m.visible) == 0 {
		m.cursor = 0
		m.offset = 0
		return
	}
	m.cursor = min(max(m.cursor, 0), len(m.visible)-1)

	rows := m.listRows()
	cursorRow := cursorRowIndex(rows, m.cursor)
	if cursorRow < m.offset {
		m.offset = cursorRow
		// Keep the group header directly above the selected row when the
		// selected row still fits below it.
		if cursorRow > 0 && rows[cursorRow-1].header != "" &&
			m.rowHeight(rows[cursorRow])+1 <= h {
			m.offset = cursorRow - 1
		}
	}
	if m.offset >= len(rows) {
		m.offset = max(len(rows)-1, 0)
	}
	used := 0
	for i := m.offset; i <= cursorRow; i++ {
		used += m.rowHeight(rows[i])
	}
	// Scroll down just far enough for the selected row to fit on screen.
	// A row taller than the viewport can only be shown from the top.
	for used > h && m.offset < cursorRow {
		used -= m.rowHeight(rows[m.offset])
		m.offset++
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

// listRow is one logical row in the list: either a project header or a to-do
// row. A to-do row may occupy several terminal lines when its title wraps.
// Headers are not selectable, so index is -1 on header rows.
type listRow struct {
	header string
	count  int
	todo   gitlab.Todo
	index  int // index into visible, -1 for headers
}

// listRows expands the filtered list into logical rows. Flat mode yields one
// row per to-do. Grouped mode emits a project header followed by its to-dos,
// ordered alphabetically by path, with to-dos that have no project last.
func (m Model) listRows() []listRow {
	if !m.grouped {
		rows := make([]listRow, 0, len(m.visible))
		for i, todo := range m.visible {
			rows = append(rows, listRow{todo: todo, index: i})
		}
		return rows
	}

	byPath := make(map[string][]int, 8)
	paths := make([]string, 0, 8)
	for i, todo := range m.visible {
		path := todo.ProjectPath()
		if _, ok := byPath[path]; !ok {
			paths = append(paths, path)
		}
		byPath[path] = append(byPath[path], i)
	}
	sort.Slice(paths, func(i, j int) bool {
		if paths[i] == "" {
			return false
		}
		if paths[j] == "" {
			return true
		}
		return strings.ToLower(paths[i]) < strings.ToLower(paths[j])
	})

	rows := make([]listRow, 0, len(m.visible)+len(paths))
	for _, path := range paths {
		label := path
		if label == "" {
			label = "Other"
		}
		rows = append(rows, listRow{header: label, count: len(byPath[path]), index: -1})
		for _, i := range byPath[path] {
			rows = append(rows, listRow{todo: m.visible[i], index: i})
		}
	}
	return rows
}

// cursorRowIndex returns the logical row holding the selected to-do.
func cursorRowIndex(rows []listRow, cursor int) int {
	for i, row := range rows {
		if row.header == "" && row.index == cursor {
			return i
		}
	}
	return 0
}

// rowIndent is the extra left padding applied to to-do rows below a header.
func (m Model) rowIndent() int {
	if m.grouped {
		return 2
	}
	return 0
}

// toggleGrouping switches between the flat and project-grouped list while
// keeping the selected to-do selected.
func (m *Model) toggleGrouping() {
	m.grouped = !m.grouped
	m.offset = 0
	m.applyFilter(true)

	if m.grouped {
		m.notice = "Grouped by project · p to ungroup"
	} else {
		m.notice = "Ungrouped"
	}
}

// sortVisible puts visible to-dos into grouped display order when grouping is
// enabled, so cursor navigation and position text follow what is on screen.
// To-dos with no project sort last. Within a project the original order is
// preserved.
func (m *Model) sortVisible() {
	if !m.grouped {
		return
	}
	sort.SliceStable(m.visible, func(i, j int) bool {
		a := m.visible[i].ProjectPath()
		b := m.visible[j].ProjectPath()
		if a == "" {
			return false
		}
		if b == "" {
			return true
		}
		return strings.ToLower(a) < strings.ToLower(b)
	})
}

func (m *Model) applyFilter(preserveSelection bool) {
	var selectedID int64
	if preserveSelection {
		if t, ok := m.selected(); ok {
			selectedID = t.ID
		}
	}

	query := strings.ToLower(strings.TrimSpace(m.filter))
	m.visible = m.visible[:0]
	for _, t := range m.todos {
		if query == "" || strings.Contains(t.SearchText(), query) {
			m.visible = append(m.visible, t)
		}
	}
	m.sortVisible()

	m.cursor = 0
	if selectedID != 0 {
		for i, t := range m.visible {
			if t.ID == selectedID {
				m.cursor = i
				break
			}
		}
	}
	m.clampOffset()
}

func (m *Model) removeTodo(id int64) {
	index := m.cursor
	m.todos = slices.DeleteFunc(m.todos, func(t gitlab.Todo) bool { return t.ID == id })
	m.applyFilter(false)
	if len(m.visible) == 0 {
		return
	}
	m.cursor = min(index, len(m.visible)-1)
	m.clampOffset()
}

func (m Model) selected() (gitlab.Todo, bool) {
	if m.cursor < 0 || m.cursor >= len(m.visible) {
		return gitlab.Todo{}, false
	}
	return m.visible[m.cursor], true
}

func (m Model) shouldAutoRefresh() bool {
	return m.interval > 0 &&
		!m.loading &&
		m.fatal == nil &&
		!m.lastRefresh.IsZero() &&
		m.now.Sub(m.lastRefresh) >= m.interval
}

func (m Model) detailVisible() bool { return m.height >= 20 }

// detailTitleLines wraps the selected title for the detail pane, capped at two
// lines so the pane cannot grow without bound.
func (m Model) detailTitleLines() []string {
	t, ok := m.selected()
	if !ok {
		return []string{""}
	}
	return wrapTitle(t.Title(), max(10, m.width-2), 2)
}

// detailHeight is the number of lines the detail pane occupies: its wrapped
// title plus the metadata, URL, description, and id lines.
func (m Model) detailHeight() int {
	return len(m.detailTitleLines()) + 4
}

func (m Model) listHeight() int {
	h := m.height - 3 // header, rule, status
	if m.detailVisible() {
		h -= 1 + m.detailHeight() // rule + detail pane
	}
	return max(h, 1)
}

func (m Model) spinnerFrame() string {
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	return frames[m.spinner%len(frames)]
}

func todoURL(t gitlab.Todo) string {
	if t.Target != nil && t.Target.WebURL != "" {
		return t.Target.WebURL
	}
	return t.TargetURL
}

func msgTime(msg tickMsg) time.Time { return time.Time(msg) }

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

func truncatePlain(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return strings.TrimSpace(fit(s, w))
}

func fmtCount(n int, state string) string {
	if state == "all" || state == "" {
		return fmt.Sprintf("%d to-dos", n)
	}
	return fmt.Sprintf("%d %s", n, state)
}
