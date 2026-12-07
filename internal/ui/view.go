package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/b7r-dev/gitlab-todo-watch/internal/gitlab"
)

const (
	rowCursorW = 2
	rowActionW = 10
	rowTypeW   = 5
	rowAgeW    = 6
	rowRefW    = 28
	rowGap     = 1
)

func (m Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return "Loading to-do list…"
	}

	var view string
	switch {
	case m.fatal != nil:
		view = m.errorView()
	case m.modalOpen:
		view = m.modalView()
	case m.help:
		view = m.helpView()
	default:
		view = m.mainView()
	}
	return fitScreen(view, m.width, m.height)
}

// fitScreen keeps Bubble Tea from scrolling when a centered box ends up one
// line taller than the terminal.
func fitScreen(view string, width, height int) string {
	lines := strings.Split(strings.TrimSuffix(view, "\n"), "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i, line := range lines {
		if lipgloss.Width(line) > width {
			lines[i] = ansi.Truncate(line, width, "…")
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) mainView() string {
	rule := faintStyle.Render(strings.Repeat("─", max(m.width, 1)))
	parts := []string{m.headerView(), rule, m.listView(m.listHeight())}
	if m.detailVisible() {
		parts = append(parts, rule, m.detailView())
	}
	parts = append(parts, m.statusView())
	return strings.Join(parts, "\n")
}

func (m Model) headerView() string {
	left := titleStyle.Render(" GLAB TODO")

	count := fmtCount(len(m.todos), m.client.State())
	if m.loading && len(m.todos) == 0 {
		count = "loading…"
	}
	if m.filter != "" {
		count = fmt.Sprintf("%d/%d %s", len(m.visible), len(m.todos), m.client.State())
		if m.client.State() == "all" {
			count = fmt.Sprintf("%d/%d to-dos", len(m.visible), len(m.todos))
		}
	}
	left += mutedStyle.Render("  ·  ") + textStyle.Render(count)
	if m.grouped {
		left += mutedStyle.Render("  ·  grouped")
	}

	if a := m.client.Action(); a != "" {
		left += mutedStyle.Render("  ·  action=" + a)
	}
	if t := m.client.Type(); t != "" {
		left += mutedStyle.Render("  ·  type=" + t)
	}

	right := ""
	switch {
	case m.loading && m.lastRefresh.IsZero():
		right = titleStyle.Render(m.spinnerFrame() + " checking GitLab")
	case m.loading:
		right = titleStyle.Render(m.spinnerFrame() + " refreshing")
	case !m.lastRefresh.IsZero():
		age := gitlab.HumanAge(m.now.Sub(m.lastRefresh))
		if age == "now" {
			right = mutedStyle.Render("updated just now")
		} else {
			right = mutedStyle.Render("updated " + age + " ago")
		}
	}

	return spread(left, right, m.width-1) + " "
}

func (m Model) listView(height int) string {
	lines := make([]string, 0, height)

	switch {
	case m.loading && len(m.todos) == 0:
		lines = append(lines, "", " "+titleStyle.Render(m.spinnerFrame()+" loading to-do items…"))

	case m.listErr != nil && len(m.todos) == 0:
		lines = append(lines, "", " "+badStyle.Render("Could not load to-dos"), "")
		for _, line := range wrapPlain(m.listErr.Error(), max(20, m.width-4), 3) {
			lines = append(lines, " "+mutedStyle.Render(line))
		}

	case len(m.todos) == 0:
		lines = append(lines, "", " "+titleStyle.Render("Inbox zero"))
		lines = append(lines, " "+mutedStyle.Render(fit(m.emptyMessage(), max(10, m.width-2))))

	case len(m.visible) == 0:
		lines = append(lines, "", " "+titleStyle.Render("No matches"))
		lines = append(lines, " "+mutedStyle.Render(fit("filter: "+m.filter+" · esc clears the filter", max(10, m.width-2))))

	default:
		rows := m.listRows()
		start := min(m.offset, len(rows))
		for i := start; i < len(rows) && len(lines) < height; i++ {
			rowLines := m.renderListRow(rows[i])
			// Scroll whole rows: stop rather than splitting a wrapped row
			// across the bottom edge of the viewport.
			if i > start && len(lines)+len(rowLines) > height {
				break
			}
			lines = append(lines, rowLines...)
		}
	}

	for len(lines) < height {
		lines = append(lines, "")
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func (m Model) emptyMessage() string {
	switch m.client.State() {
	case "done":
		return "No completed to-dos."
	case "all":
		return "No to-dos at all."
	default:
		return "Nothing needs your attention. Enjoy the quiet."
	}
}

func (m Model) rowLayout() (showAction, showType, showRef, showAge bool, refW, titleW int) {
	w := max(m.width, 1)
	indent := m.rowIndent()
	showAction = w >= 40
	showType = w >= 48
	showAge = w >= 58
	if m.grouped {
		// The project path is in the group header, so a short target ref is
		// enough and fits in much narrower terminals.
		showRef = w >= 72
		refW = 6
	} else {
		showRef = w >= 104
		refW = rowRefW
	}

	for {
		fixed := rowCursorW + indent
		if showAction {
			fixed += rowGap + rowActionW
			if !showType {
				fixed += rowGap
			}
		}
		if showType {
			fixed += rowGap + rowTypeW + rowGap
		}
		if showRef {
			fixed += rowGap + refW
		}
		if showAge {
			fixed += rowGap + rowAgeW
		}
		titleW = w - fixed
		if titleW >= 10 {
			return
		}
		switch {
		case showRef:
			showRef = false
		case showAge:
			showAge = false
		case showType:
			showType = false
		case showAction:
			showAction = false
		default:
			return
		}
	}
}

func (m Model) renderGroupHeader(row listRow) string {
	count := fmt.Sprintf("%d", row.count)
	maxLabel := max(m.width-rowCursorW-2-len(count), 4)
	label := sanitize(row.header)
	if lipgloss.Width(label) > maxLabel {
		label = ansi.Truncate(label, maxLabel, "…")
	}
	return "  " + boldStyle.Render(label) + "  " + faintStyle.Render(count)
}

// maxTitleLines caps how many lines a wrapped title may occupy so one very
// long title cannot swallow the whole viewport.
const maxTitleLines = 3

// wrapTitle wraps a title to width cells, breaking words only when a single
// word is too long. It returns at least one line and never more than maxLines;
// when the title does not fit, the last line ends with an ellipsis.
func wrapTitle(title string, width, maxLines int) []string {
	if width <= 0 || maxLines <= 0 {
		return []string{""}
	}
	title = sanitize(strings.TrimSpace(title))
	if title == "" {
		return []string{""}
	}
	wrapped := ansi.Hardwrap(ansi.Wordwrap(title, width, ""), width, false)
	lines := strings.Split(wrapped, "\n")
	for len(lines) > 1 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		// Force an ellipsis: the final kept line may already fill the width.
		last := ansi.Truncate(lines[maxLines-1], max(width-lipgloss.Width("…"), 0), "")
		lines[maxLines-1] = last + "…"
	}
	return lines
}

// rowHeight is how many terminal lines a list row occupies once titles wrap.
func (m Model) rowHeight(row listRow) int {
	if row.header != "" {
		return 1
	}
	_, _, _, _, _, titleW := m.rowLayout()
	return len(wrapTitle(row.todo.Title(), titleW, maxTitleLines))
}

func (m Model) renderListRow(row listRow) []string {
	if row.header != "" {
		return []string{m.renderGroupHeader(row)}
	}
	return m.renderRows(row.todo, row.index == m.cursor)
}

// renderRows renders a to-do as one or more lines, wrapping the title under
// the title column while keeping the cursor, action, type, ref, and age
// columns aligned.
func (m Model) renderRows(t gitlab.Todo, selected bool) []string {
	showAction, showType, showRef, showAge, refW, titleW := m.rowLayout()

	var bg lipgloss.TerminalColor
	fg := lipgloss.TerminalColor(cText)
	cursor := "  "
	titleFg := lipgloss.TerminalColor(cText)
	if selected {
		bg = cSelBg
		fg = cSelFg
		cursor = "▸ "
		titleFg = cSelFg
	}

	action, actionFg := actionInfo(t.ActionName)
	if selected {
		actionFg = cSelFg
	}
	typeFg := lipgloss.TerminalColor(cMuted)
	refFg := lipgloss.TerminalColor(cFaint)
	ageFg := lipgloss.TerminalColor(cFaint)
	if selected {
		typeFg = cSelFg
		refFg = cSelFg
		ageFg = cSelFg
	}

	var prefix strings.Builder
	prefix.WriteString(renderCell(cursor, rowCursorW, fg, bg, selected))
	if indent := m.rowIndent(); indent > 0 {
		prefix.WriteString(renderCell(strings.Repeat(" ", indent), indent, nil, bg, false))
	}
	if showAction {
		prefix.WriteString(renderCell(" ", rowGap, nil, bg, false))
		prefix.WriteString(renderCell(action, rowActionW, actionFg, bg, selected))
	}
	if showType {
		prefix.WriteString(renderCell(" ", rowGap, nil, bg, false))
		prefix.WriteString(renderCell(typeLabel(t.TargetType), rowTypeW, typeFg, bg, false))
		prefix.WriteString(renderCell(" ", rowGap, nil, bg, false))
	}
	if showAction && !showType {
		prefix.WriteString(renderCell(" ", rowGap, nil, bg, false))
	}

	var suffix strings.Builder
	if showRef {
		suffix.WriteString(renderCell(" ", rowGap, nil, bg, false))
		// Keep the "!123"/"#123" suffix visible on long project paths.
		ref := t.Ref()
		if m.grouped {
			ref = t.ShortRef()
		}
		suffix.WriteString(renderCell(fitLeft(ref, refW), refW, refFg, bg, false))
	}
	if showAge {
		suffix.WriteString(renderCell(" ", rowGap, nil, bg, false))
		suffix.WriteString(renderCell(t.Age(m.now), rowAgeW, ageFg, bg, false))
	}

	titleStart := lipgloss.Width(prefix.String())
	suffixWidth := max(m.width-titleStart-titleW, 0)
	prefixRest := renderCell("", titleStart, nil, bg, false)
	suffixRest := renderCell("", suffixWidth, nil, bg, false)

	titleLines := wrapTitle(t.Title(), titleW, maxTitleLines)
	lines := make([]string, 0, len(titleLines))
	for i, text := range titleLines {
		var line strings.Builder
		if i == 0 {
			line.WriteString(prefix.String())
		} else {
			line.WriteString(prefixRest)
		}
		line.WriteString(renderCell(text, titleW, titleFg, bg, selected))
		if i == 0 {
			line.WriteString(suffix.String())
		} else {
			line.WriteString(suffixRest)
		}
		lines = append(lines, line.String())
	}
	return lines
}

func renderCell(text string, width int, fg, bg lipgloss.TerminalColor, bold bool) string {
	style := lipgloss.NewStyle().Width(width).MaxWidth(width)
	if fg != nil {
		style = style.Foreground(fg)
	}
	if bg != nil {
		style = style.Background(bg)
	}
	if bold {
		style = style.Bold(true)
	}
	return style.Render(fit(text, width))
}

func (m Model) detailView() string {
	t, ok := m.selected()
	if !ok {
		return strings.Join([]string{"", " " + mutedStyle.Render("Select an item to see details."), "", "", ""}, "\n")
	}

	meta := make([]string, 0, 6)
	if ref := t.Ref(); ref != "" {
		meta = append(meta, ref)
	}
	meta = append(meta, typeLabel(t.TargetType), eventPhrase(t.ActionName))
	if author := t.AuthorName(); author != "" {
		meta = append(meta, "by "+author)
	}
	if age := t.Age(m.now); age != "" {
		meta = append(meta, age+" ago")
	}

	url := todoURL(t)
	if url == "" {
		url = "no web URL"
	}
	desc := t.Description()
	if desc == "" {
		desc = "No description"
	}

	idLine := fmt.Sprintf("todo #%d", t.ID)
	if t.Target != nil && t.Target.State != "" {
		idLine += " · " + t.Target.State
	}
	if t.CreatedAt != nil {
		idLine += " · created " + t.CreatedAt.Local().Format("2006-01-02 15:04")
	}

	contentWidth := max(10, m.width-2)
	lines := make([]string, 0, m.detailHeight())
	for _, titleLine := range m.detailTitleLines() {
		lines = append(lines, " "+boldStyle.Render(fit(titleLine, contentWidth)))
	}
	lines = append(lines,
		" "+mutedStyle.Render(fit(strings.Join(meta, " · "), contentWidth)),
		" "+faintStyle.Render(fit(url, contentWidth)),
		" "+faintStyle.Render(fit("› "+desc, contentWidth)),
		" "+mutedStyle.Render(fit(idLine, contentWidth)),
	)
	return strings.Join(lines, "\n")
}

func (m Model) statusView() string {
	switch {
	case m.confirming:
		title := ""
		if t, ok := m.selected(); ok {
			title = truncatePlain(t.Title(), max(12, m.width-36))
		}
		msg := fmt.Sprintf(" Mark %q as done?   y yes · n no ", title)
		return lipgloss.NewStyle().
			Foreground(cSelFg).Background(cSelBg).Bold(true).
			Width(m.width).Render(fit(msg, m.width))

	case m.filterMode:
		left := titleStyle.Render(" / ") + textStyle.Render(m.filter+"▏")
		right := mutedStyle.Render("enter apply · esc clear · ↑↓ move ")
		return spread(left, right, m.width)

	case m.listErr != nil:
		left := " " + badStyle.Render("! "+firstLine(m.listErr.Error()))
		right := mutedStyle.Render("r retry · q quit ")
		return spread(left, right, m.width)

	case m.notice != "":
		style := goodStyle
		if strings.HasPrefix(m.notice, "Could not") {
			style = badStyle
		}
		left := " " + style.Render(m.notice)
		return spread(left, m.positionText(), m.width)

	default:
		left := " " + mutedStyle.Render(m.hints())
		return spread(left, m.positionText(), m.width)
	}
}

func (m Model) hints() string {
	if len(m.visible) == 0 {
		if m.filter != "" {
			return "esc clear filter · r refresh · ? help · q quit"
		}
		return "r refresh · / filter · ? help · q quit"
	}
	switch {
	case m.width >= 100:
		return "↵ details · o browser · d done · r refresh · / filter · p group · ? help · q quit"
	case m.width >= 62:
		return "↵ details · d done · r refresh · p group · / filter · ? help"
	case m.width >= 38:
		return "↵ details · d done · r refresh · ? help"
	default:
		return "? help · q quit"
	}
}

func (m Model) positionText() string {
	if len(m.visible) == 0 {
		return ""
	}
	pos := fmt.Sprintf("%d/%d ", m.cursor+1, len(m.visible))
	if m.filter != "" {
		pos = fmt.Sprintf("%d/%d filtered ", m.cursor+1, len(m.visible))
	}
	return mutedStyle.Render(pos)
}

func (m Model) errorView() string {
	contentWidth := max(20, min(70, m.width-10))
	wrap := func(s string) []string { return wrapPlain(s, contentWidth, 4) }

	var body strings.Builder
	body.WriteString(titleStyle.Render("Can't reach your GitLab to-dos") + "\n\n")
	body.WriteString(boldStyle.Render(m.fatal.Summary) + "\n\n")
	for _, line := range wrap(m.fatal.Hint) {
		body.WriteString(mutedStyle.Render(line) + "\n")
	}
	if m.fatal.Detail != "" {
		body.WriteString("\n")
		for _, line := range wrap(m.fatal.Detail) {
			body.WriteString(faintStyle.Render(line) + "\n")
		}
	}
	body.WriteString("\n" + textStyle.Render("r retry · q quit"))

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cAccent).
		Padding(1, 2).
		Render(body.String())

	if m.width < 36 || m.height < 12 {
		return box
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

func (m Model) helpView() string {
	rows := [][2]string{
		{"j / k, ↑ / ↓", "move selection / scroll details"},
		{"g / G, home / end", "jump to top / bottom"},
		{"pgup / pgdn", "move a page"},
		{"enter", "open details modal"},
		{"o", "open in browser"},
		{"d", "mark selected as done"},
		{"p", "group by project"},
		{"r", "refresh now"},
		{"/", "filter the list"},
		{"esc", "close details / clear filter"},
		{"?", "toggle this help"},
		{"q", "quit"},
	}

	var body strings.Builder
	body.WriteString(titleStyle.Render("GLAB TODO") + mutedStyle.Render("  shortcuts") + "\n\n")
	for _, row := range rows {
		body.WriteString(fmt.Sprintf("%s  %s\n",
			titleStyle.Render(fit(row[0], 20)),
			textStyle.Render(row[1]),
		))
	}
	body.WriteString("\n" + mutedStyle.Render("press any key to return"))

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cAccent).
		Padding(1, 2).
		Render(body.String())

	if m.width < 40 || m.height < 16 {
		return box
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

func spread(left, right string, width int) string {
	if width <= 0 {
		return ""
	}
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	if lw+rw+1 > width {
		right = ""
		rw = 0
		if lw > width {
			left = ansi.Truncate(left, width, "…")
			lw = lipgloss.Width(left)
		}
	}
	gap := max(width-lw-rw, 0)
	return left + strings.Repeat(" ", gap) + right
}

func wrapPlain(s string, width, maxLines int) []string {
	if width <= 0 {
		return nil
	}
	style := lipgloss.NewStyle().Width(width)

	var wrapped []string
	for _, paragraph := range strings.Split(sanitizeLines(s), "\n") {
		paragraph = strings.TrimSpace(paragraph)
		if paragraph == "" {
			if len(wrapped) > 0 && wrapped[len(wrapped)-1] != "" {
				wrapped = append(wrapped, "")
			}
			continue
		}
		wrapped = append(wrapped, strings.Split(style.Render(paragraph), "\n")...)
	}
	for len(wrapped) > 0 && wrapped[len(wrapped)-1] == "" {
		wrapped = wrapped[:len(wrapped)-1]
	}
	if len(wrapped) > maxLines {
		wrapped = append(wrapped[:maxLines], "…")
	}
	return wrapped
}

// sanitizeLines is sanitize without collapsing line breaks.
func sanitizeLines(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		switch {
		case r == '\r':
			continue
		case r == '\t':
			out = append(out, ' ')
		case r == '\n':
			out = append(out, '\n')
		case r < 0x20 || r == 0x7f:
			continue
		default:
			out = append(out, r)
		}
	}
	return string(out)
}
