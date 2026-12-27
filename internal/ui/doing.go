package ui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/hub"
)

// doing säger vad den som har skärmen framme håller på med, så som det
// visas för andra efter namnet. Alla inloggade ser det. Därför står här
// bara vilken del av Kodbox det är, aldrig vilket projekt, vilken kanal,
// fil eller vilket brev.
func doing(s screen) string {
	switch s.(type) {
	case *menu:
		return "på huvudmenyn"
	case *chat:
		return "chattar"
	case *projects, *project, *history:
		return "tittar på projekt"
	case *files:
		return "läser kod"
	case *editor:
		return "kodar"
	case *runs:
		return "kör kod"
	case *gitHub, *gitHubItems:
		return "är på GitHub"
	case *archive:
		return "i filarkivet"
	case *board:
		return "vid anslagstavlan"
	case *mailbox:
		return "läser post"
	case *doors:
		return "i Doors"
	case *towerHall, *towerPlay:
		return "i Ormtornet"
	case *who:
		return "ser vilka som är inne"
	case *info:
		return "läser Info"
	case *keys:
		return "ser över sina nycklar"
	case *sysop:
		return "sköter Kodbox"
	}
	return ""
}

// tell berättar för de andra vad sessionen gör nu.
func (a App) tell() {
	if a.env.client != nil {
		a.env.deps.Hub.SetDoing(a.env.client, doing(a.screen))
	}
}

// othersLine är raden på huvudmenyn med vad de andra som är inne gör.
// De som är borta står sist, och de som inte ryms räknas i slutet. Den
// är tom när ingen annan är inne.
func othersLine(online []hub.Presence, self int64, width int) string {
	var parts, away []string
	for _, p := range online {
		switch {
		case p.AccountID == self:
		case p.Away:
			away = append(away, styleDim.Render(p.Name+" är borta"))
		default:
			parts = append(parts, strings.TrimSpace(styleBold.Render(p.Name)+" "+styleDim.Render(p.Doing)))
		}
	}
	parts = append(parts, away...)
	sep := styleDim.Render(" · ")
	line := ""
	for i, part := range parts {
		next := part
		if i > 0 {
			next = line + sep + part
		}
		rest := ""
		if left := len(parts) - i - 1; left > 0 {
			rest = fmt.Sprintf(" +%d", left)
		}
		if lipgloss.Width(next)+len(rest) > width {
			more := styleDim.Render(fmt.Sprintf(" +%d", len(parts)-i))
			if i > 0 {
				return line + more
			}
			// Inte ens den första ryms: kapa den.
			if rest != "" {
				rest = styleDim.Render(rest)
			}
			return ansi.Truncate(part, max(width-lipgloss.Width(rest), 1), "…") + rest
		}
		line = next
	}
	return line
}
