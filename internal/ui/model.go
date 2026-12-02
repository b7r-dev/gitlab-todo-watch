package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
		m.move(max(1, m.listHeight()))
	case "pgup", "ctrl+u":
		m.move(-max(1, m.listHeight()))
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

func (m *Model) clampOffset() {
	h := m.listHeight()
	if len(m.visible) == 0 {
		m.cursor = 0
		m.offset = 0
		return
	}
	m.cursor = min(max(m.cursor, 0), len(m.visible)-1)
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+h {
		m.offset = m.cursor - h + 1
	}
	if maxOffset := len(m.visible) - h; m.offset > maxOffset {
		m.offset = max(maxOffset, 0)
	}
	if m.offset < 0 {
		m.offset = 0
	}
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

func (m Model) listHeight() int {
	h := m.height - 3 // header, rule, status
	if m.detailVisible() {
		h -= 6 // rule + five detail lines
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
