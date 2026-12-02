package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/b7r-dev/gitlab-todo-watch/internal/gitlab"
)

func (m *Model) openModal() {
	if _, ok := m.selected(); !ok {
		return
	}
	m.modalOpen = true
	m.modalScroll = 0
	m.buildModal()
}

func (m *Model) buildModal() {
	todo, ok := m.selected()
	if !ok {
		m.modalOpen = false
		return
	}
	m.modalTodoID = todo.ID
	m.modalWidth = m.modalInnerWidth()
	m.modalLines = m.renderModalBody(todo, m.modalWidth)
	m.clampModalScroll()
}

func (m Model) handleModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q", "enter":
		m.modalOpen = false

	case "o":
		if todo, ok := m.selected(); ok && todo.ID == m.modalTodoID {
			if url := todoURL(todo); url != "" {
				m.modalOpen = false
				m.notice = "Opening " + url
				return m, openCmd(url)
			}
			m.notice = "This to-do has no web URL"
		}

	case "j", "down":
		m.modalScroll++
	case "k", "up":
		m.modalScroll--
	case "pgdown", "ctrl+d":
		m.modalScroll += m.modalBodyHeight()
	case "pgup", "ctrl+u":
		m.modalScroll -= m.modalBodyHeight()
	case "g", "home":
		m.modalScroll = 0
	case "G", "end":
		m.modalScroll = m.modalMaxScroll()
	case "?":
		m.modalOpen = false
		m.help = true
	}

	m.clampModalScroll()
	return m, nil
}

func (m Model) modalOuterWidth() int {
	if m.width < 44 {
		return max(20, m.width-2)
	}
	return min(max(36, m.width-8), 108)
}

func (m Model) modalInnerWidth() int {
	return max(12, m.modalOuterWidth()-6)
}

func (m Model) modalOuterHeight() int {
	if m.height < 16 {
		return max(8, m.height-2)
	}
	return min(max(12, m.height-2), 44)
}

func (m Model) modalBodyHeight() int {
	return max(1, m.modalOuterHeight()-6)
}

func (m Model) modalMaxScroll() int {
	return max(0, len(m.modalLines)-m.modalBodyHeight())
}

func (m *Model) clampModalScroll() {
	m.modalScroll = min(max(m.modalScroll, 0), m.modalMaxScroll())
}

func (m Model) renderModalBody(todo gitlab.Todo, width int) []string {
	lines := make([]string, 0, 24)
	add := func(text string, style lipgloss.Style) {
		rendered := style.Width(width).Render(text)
		for _, line := range strings.Split(rendered, "\n") {
			lines = append(lines, ansi.Truncate(line, width, "…"))
		}
	}

	add(todo.Title(), lipgloss.NewStyle().Bold(true).Foreground(cAccent).MarginBottom(1))

	meta := make([]string, 0, 6)
	if ref := todo.Ref(); ref != "" {
		meta = append(meta, ref)
	}
	meta = append(meta, typeLabel(todo.TargetType), eventPhrase(todo.ActionName))
	if author := todo.AuthorName(); author != "" {
		meta = append(meta, "by "+author)
	}
	if age := todo.Age(m.now); age != "" {
		meta = append(meta, age+" ago")
	}
	add(strings.Join(meta, " · "), mutedStyle)

	details := []string{fmt.Sprintf("todo #%d", todo.ID)}
	if todo.Target != nil && todo.Target.State != "" {
		details = append(details, todo.Target.State)
	}
	if todo.CreatedAt != nil {
		details = append(details, "created "+todo.CreatedAt.Local().Format("2006-01-02 15:04"))
	}
	add(strings.Join(details, " · "), faintStyle)

	if url := todoURL(todo); url != "" {
		add(url, faintStyle)
	}

	lines = append(lines, "", faintStyle.Render(strings.Repeat("─", width)), "")

	description := ""
	if todo.Target != nil {
		description = strings.TrimSpace(todo.Target.Description)
	}
	body := strings.TrimSpace(todo.Body)

	if description != "" {
		lines = append(lines, renderMarkdown(description, width)...)
	}
	if body != "" && body != description {
		if description != "" {
			lines = append(lines, "", boldStyle.Render("Note"), "")
		}
		lines = append(lines, renderMarkdown(body, width)...)
	}
	if description == "" && body == "" {
		lines = append(lines, mutedStyle.Render("No description provided."))
	}

	return trimBlankTail(lines)
}

func renderMarkdown(markdown string, width int) []string {
	markdown = strings.TrimSpace(sanitizeLines(markdown))
	if markdown == "" {
		return nil
	}

	style := styles.DarkStyleConfig
	zero := uint(0)
	style.Document.Margin = &zero
	style.Document.BlockPrefix = ""
	style.Document.BlockSuffix = ""
	// Glamour's default H2-H6 prefixes print the literal "##"/"###" markers.
	// The terminal styles already show hierarchy, so hide the syntax.
	style.H2.Prefix = ""
	style.H3.Prefix = ""
	style.H4.Prefix = ""
	style.H5.Prefix = ""
	style.H6.Prefix = ""

	renderer, err := glamour.NewTermRenderer(
		glamour.WithStyles(style),
		glamour.WithWordWrap(max(10, width)),
		glamour.WithPreservedNewLines(),
		glamour.WithTableWrap(true),
	)
	if err != nil {
		return plainMarkdown(markdown, width)
	}

	rendered, err := renderer.Render(markdown)
	if err != nil {
		return plainMarkdown(markdown, width)
	}
	rendered = strings.Trim(rendered, "\n")

	lines := make([]string, 0, strings.Count(rendered, "\n")+1)
	for _, line := range strings.Split(rendered, "\n") {
		lines = append(lines, ansi.Truncate(line, width, "…"))
	}
	return trimBlankTail(lines)
}

func plainMarkdown(markdown string, width int) []string {
	rendered := lipgloss.NewStyle().Width(width).Foreground(cText).Render(markdown)
	lines := strings.Split(rendered, "\n")
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], width, "…")
	}
	return trimBlankTail(lines)
}

func trimBlankTail(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func (m Model) modalView() string {
	width := m.modalInnerWidth()
	bodyHeight := m.modalBodyHeight()

	lines := m.modalLines
	if len(lines) == 0 {
		if todo, ok := m.selected(); ok {
			lines = m.renderModalBody(todo, width)
		}
	}

	maxScroll := max(0, len(lines)-bodyHeight)
	scroll := min(max(m.modalScroll, 0), maxScroll)
	end := min(scroll+bodyHeight, len(lines))
	visible := append([]string(nil), lines[scroll:end]...)
	for len(visible) < bodyHeight {
		visible = append(visible, "")
	}

	// Pad every line to exactly the content width before handing the block to
	// lipgloss. Width()+wrapping on already-styled markdown can add a line and
	// push the footer off screen.
	pad := func(line string) string {
		line = ansi.Truncate(line, width, "…")
		return line + strings.Repeat(" ", max(0, width-lipgloss.Width(line)))
	}
	for i := range visible {
		visible[i] = pad(visible[i])
	}

	hint := "esc close · j/k scroll · o browser"
	switch {
	case width < 26:
		hint = "esc close"
	case width < 48:
		hint = "esc close · j/k scroll"
	}
	footer := pad(spread(mutedStyle.Render(hint), m.modalPosition(scroll, maxScroll), width))

	content := strings.Join(visible, "\n") + "\n" +
		pad(faintStyle.Render(strings.Repeat("─", width))) + "\n" +
		footer

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cAccent).
		Padding(1, 2).
		Render(content)

	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

func (m Model) modalPosition(scroll, maxScroll int) string {
	if maxScroll <= 0 {
		return mutedStyle.Render("all ")
	}
	percent := scroll * 100 / maxScroll
	return mutedStyle.Render(fmt.Sprintf("%d%% ", min(percent, 100)))
}
