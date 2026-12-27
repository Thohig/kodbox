package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// pager visar färdiga rader som man kan bläddra i, uppåt och nedåt och
// i sidled när raderna är bredare än skärmen.
type pager struct {
	lines []string
	top   int // första raden som visas
	left  int // första kolumnen som visas
}

// update tar hand om bläddringstangenter. Svaret säger om tangenten
// var en sådan.
func (p *pager) update(key tea.KeyPressMsg, rows int) bool {
	switch key.String() {
	case "up", "k":
		p.top--
	case "down", "j":
		p.top++
	case "pgup":
		p.top -= max(rows-1, 1)
	case "pgdown", "space":
		p.top += max(rows-1, 1)
	case "home", "g":
		p.top, p.left = 0, 0
	case "end", "G":
		p.top = len(p.lines)
	case "left":
		p.left = max(p.left-8, 0)
	case "right":
		p.left += 8
	default:
		return false
	}
	p.clamp(rows)
	return true
}

func (p *pager) clamp(rows int) {
	p.top = min(max(p.top, 0), max(len(p.lines)-rows, 0))
}

func (p *pager) view(width, rows int) string {
	p.clamp(rows)
	end := min(p.top+rows, len(p.lines))
	out := make([]string, 0, rows)
	for _, line := range p.lines[p.top:end] {
		if p.left > 0 {
			line = ansi.Cut(line, p.left, p.left+width)
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// position är en kort text om var i texten man står, för statusraden.
func (p *pager) position(rows int) string {
	if len(p.lines) <= rows {
		return ""
	}
	end := min(p.top+rows, len(p.lines))
	return styleDim.Render("rad " + itoa(p.top+1) + "–" + itoa(end) + " av " + itoa(len(p.lines)))
}

// window ger det fönster av en lista med n rader som ska visas när
// raden selected är vald och det finns plats för rows rader.
func window(n, selected, rows int) (start, end int) {
	start = min(max(selected-rows/2, 0), max(n-rows, 0))
	return start, min(start+rows, n)
}
