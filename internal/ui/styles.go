package ui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Bara de sexton grundfärgerna används, så att det ser rätt ut i alla
// terminaler och följer användarens eget färgtema.
var (
	cyan    = lipgloss.Color("14")
	magenta = lipgloss.Color("13")
	yellow  = lipgloss.Color("11")
	green   = lipgloss.Color("10")
	red     = lipgloss.Color("9")
	grey    = lipgloss.Color("8")

	styleTitle  = lipgloss.NewStyle().Foreground(cyan).Bold(true)
	styleAccent = lipgloss.NewStyle().Foreground(magenta).Bold(true)
	styleKey    = lipgloss.NewStyle().Foreground(yellow).Bold(true)
	styleGood   = lipgloss.NewStyle().Foreground(green)
	styleError  = lipgloss.NewStyle().Foreground(red)
	styleDim    = lipgloss.NewStyle().Foreground(grey)
	styleBold   = lipgloss.NewStyle().Bold(true)
)

const bannerWide = `██╗  ██╗ ██████╗ ██████╗ ██████╗  ██████╗ ██╗  ██╗
██║ ██╔╝██╔═══██╗██╔══██╗██╔══██╗██╔═══██╗╚██╗██╔╝
█████╔╝ ██║   ██║██║  ██║██████╔╝██║   ██║ ╚███╔╝
██╔═██╗ ██║   ██║██║  ██║██╔══██╗██║   ██║ ██╔██╗
██║  ██╗╚██████╔╝██████╔╝██████╔╝╚██████╔╝██╔╝ ██╗
╚═╝  ╚═╝ ╚═════╝ ╚═════╝ ╚═════╝  ╚═════╝ ╚═╝  ╚═╝`

const bannerNarrow = `▓▒░ KODBOX ░▒▓`

// banner väljer den stora logotypen när den får plats, annars den lilla.
func banner(width int, roomy bool) string {
	if roomy && width >= lipgloss.Width(bannerWide)+2 {
		return styleTitle.Render(bannerWide)
	}
	return styleTitle.Render(bannerNarrow)
}

// wrap bryter text till given bredd.
func wrap(text string, width int) string {
	return lipgloss.NewStyle().Width(width).Render(text)
}

// clip kapar varje rad till bredden och texten till höjden, så att inget
// kan spilla över och förstöra resten av skärmen.
func clip(text string, width, height int) string {
	lines := strings.Split(text, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	return strings.Join(lines, "\n")
}

// newInput ger ett textfält utan blinkande markör. Blinkandet skulle
// rita om skärmen två gånger i sekunden för varje ansluten användare.
func newInput(prompt string, limit int) textinput.Model {
	in := textinput.New()
	in.Prompt = prompt
	in.CharLimit = limit
	styles := textinput.DefaultDarkStyles()
	styles.Focused.Prompt = styleKey
	styles.Cursor.Blink = false
	in.SetStyles(styles)
	in.Focus()
	return in
}

// ansiTruncate kortar en rad som kan innehålla färger.
func ansiTruncate(line string, width int) string { return ansi.Truncate(line, width, "…") }
