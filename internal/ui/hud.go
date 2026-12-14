package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/thiagokimo/nix-painel/internal/hud"
)

// hudMinBody is how many rows the panels keep under the HUD. When the HUD
// would leave them fewer (a short or narrow screen, where its rows wrap), the
// one-line header stays instead.
const hudMinBody = 8

func (s styles) tone(t hud.Tone) lipgloss.Style {
	switch t {
	case hud.OK:
		return s.toneOK
	case hud.Warn:
		return s.kind[Script]
	case hud.Bad:
		return s.errText
	case hud.Info:
		return s.kind[Link]
	case hud.Dim:
		return s.muted
	}
	return s.fg
}

// chip draws one reading: label in muted, then the bar or dot in its tone, then
// the value.
func (m Model) chip(c hud.Chip) string {
	s := m.styles
	t := s.tone(c.Tone)
	var parts []string
	if c.Dot {
		dot := "●"
		if c.Tone == hud.Dim {
			dot = "○"
		}
		parts = append(parts, t.Render(dot))
	}
	if c.Label != "" {
		parts = append(parts, s.muted.Render(c.Label))
	}
	if c.Gauge >= 0 {
		parts = append(parts, t.Render(hud.Bar(c.Gauge)))
	}
	value := s.bright
	if c.Gauge < 0 && c.Tone != hud.Plain {
		value = t
	}
	parts = append(parts, value.Render(c.Value))
	return strings.Join(parts, " ")
}

// hudBox is the gauge panel that takes the header's place: who and when in
// its top border, then the rows of readings, each wrapped to the width. It's
// empty before the first reading, or when it would crowd the panels out
// (see hudMinBody), given the footer's height.
func (m Model) hudBox(footerH int) string {
	if m.snap.Time.IsZero() || m.width < 30 {
		return ""
	}
	s := m.styles
	inner := m.width - 2
	textW := inner - 2

	const gap = "   "
	var lines []string
	for _, row := range hud.Rows(m.snap) {
		line := ""
		for _, c := range row {
			ch := m.chip(c)
			switch {
			case line == "":
				line = ch
			case lipgloss.Width(line)+len(gap)+lipgloss.Width(ch) <= textW:
				line += gap + ch
			default:
				lines = append(lines, line)
				line = ch
			}
		}
		lines = append(lines, line)
	}

	who := " " + s.accent.Bold(true).Render(m.cfg.User+"@"+m.cfg.Host) + s.promptSign.Render(" ~ ❯ ") + s.bright.Render("painel") + " "
	when := " " + s.muted.Render(m.now.Format("Mon 2 Jan · 15:04")) + " "
	fill := inner - 1 - lipgloss.Width(who) - lipgloss.Width(when) - 1
	if fill < 0 {
		when = ""
		fill = inner - 1 - lipgloss.Width(who)
	}
	if fill < 0 {
		who, fill = "", inner-1
	}
	b := s.border
	var sb strings.Builder
	sb.WriteString(b.Render("╭─") + who + b.Render(strings.Repeat("─", fill)))
	if when != "" {
		sb.WriteString(when + b.Render("─"))
	}
	sb.WriteString(b.Render("╮"))
	for _, l := range lines {
		l = ansi.Truncate(l, textW, "…")
		pad := max(textW-lipgloss.Width(l), 0)
		sb.WriteString("\n" + b.Render("│") + " " + l + strings.Repeat(" ", pad) + " " + b.Render("│"))
	}
	sb.WriteString("\n" + b.Render("╰"+strings.Repeat("─", max(inner, 0))+"╯"))
	if len(lines)+2 > m.height-footerH-hudMinBody {
		return ""
	}
	return sb.String()
}
