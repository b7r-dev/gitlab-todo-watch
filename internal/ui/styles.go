package ui

import (
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

var (
	cAccent = lipgloss.AdaptiveColor{Light: "#C2410C", Dark: "#FB923C"}
	cText   = lipgloss.AdaptiveColor{Light: "#1F2937", Dark: "#E5E7EB"}
	cMuted  = lipgloss.AdaptiveColor{Light: "#6B7280", Dark: "#9CA3AF"}
	cFaint  = lipgloss.AdaptiveColor{Light: "#9CA3AF", Dark: "#6B7280"}
	cGood   = lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#4ADE80"}
	cBad    = lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F87171"}

	cSelBg = lipgloss.AdaptiveColor{Light: "#FED7AA", Dark: "#4A2E1A"}
	cSelFg = lipgloss.AdaptiveColor{Light: "#431407", Dark: "#FFEDD5"}

	cPink   = lipgloss.AdaptiveColor{Light: "#BE185D", Dark: "#F472B6"}
	cBlue   = lipgloss.AdaptiveColor{Light: "#1D4ED8", Dark: "#60A5FA"}
	cRed    = lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F87171"}
	cAmber  = lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"}
	cCyan   = lipgloss.AdaptiveColor{Light: "#0E7490", Dark: "#22D3EE"}
	cPurple = lipgloss.AdaptiveColor{Light: "#7E22CE", Dark: "#C084FC"}
)

var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(cAccent)
	boldStyle  = lipgloss.NewStyle().Bold(true).Foreground(cText)
	textStyle  = lipgloss.NewStyle().Foreground(cText)
	mutedStyle = lipgloss.NewStyle().Foreground(cMuted)
	faintStyle = lipgloss.NewStyle().Foreground(cFaint)
	goodStyle  = lipgloss.NewStyle().Foreground(cGood)
	badStyle   = lipgloss.NewStyle().Foreground(cBad)
)

func actionInfo(action string) (string, lipgloss.TerminalColor) {
	switch action {
	case "assigned":
		return "assigned", cPink
	case "mentioned":
		return "mention", cBlue
	case "build_failed":
		return "build fail", cRed
	case "marked":
		return "marked", cAmber
	case "approval_required":
		return "approval", cCyan
	case "review_requested":
		return "review req", cCyan
	case "directly_addressed":
		return "@direct", cPurple
	case "unmergeable":
		return "conflict", cRed
	case "":
		return "—", cMuted
	default:
		return fit(action, 10), cMuted
	}
}

func eventPhrase(action string) string {
	switch action {
	case "assigned":
		return "assigned to you"
	case "mentioned":
		return "you were mentioned"
	case "build_failed":
		return "pipeline failed"
	case "marked":
		return "marked"
	case "approval_required":
		return "approval required"
	case "review_requested":
		return "review requested"
	case "directly_addressed":
		return "directly addressed"
	case "unmergeable":
		return "cannot be merged"
	case "":
		return "to-do"
	default:
		return action
	}
}

func typeLabel(targetType string) string {
	switch targetType {
	case "MergeRequest":
		return "MR"
	case "Issue":
		return "Issue"
	case "":
		return "—"
	default:
		return fit(targetType, 5)
	}
}

// fit truncates or pads s to exactly w terminal cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = sanitize(s)
	if runewidth.StringWidth(s) > w {
		if w == 1 {
			return "…"
		}
		return runewidth.Truncate(s, w, "…")
	}
	return runewidth.FillRight(s, w)
}

// fitLeft truncates s from the left, keeping the most specific suffix.
func fitLeft(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = sanitize(s)
	if runewidth.StringWidth(s) <= w {
		return runewidth.FillLeft(s, w)
	}
	runes := []rune(s)
	for len(runes) > 0 && runewidth.StringWidth("…"+string(runes)) > w {
		runes = runes[1:]
	}
	return runewidth.FillLeft("…"+string(runes), w)
}

func sanitize(s string) string {
	s = replaceControls(s)
	s = joinLines(s)
	return s
}

func replaceControls(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if r == '\t' {
			out = append(out, ' ')
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		out = append(out, r)
	}
	return string(out)
}

func joinLines(s string) string {
	out := make([]rune, 0, len(s))
	space := false
	for _, r := range s {
		if r == '\n' || r == '\r' {
			space = true
			continue
		}
		if space {
			out = append(out, ' ')
			space = false
		}
		out = append(out, r)
	}
	return string(out)
}
