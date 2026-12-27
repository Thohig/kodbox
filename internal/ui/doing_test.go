package ui

import (
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/hub"
)

func TestOthersLine(t *testing.T) {
	online := []hub.Presence{
		{AccountID: 1, Name: "Åsa", Doing: "på huvudmenyn"},
		{AccountID: 2, Name: "Bo", Away: true},
		{AccountID: 3, Name: "Cia", Doing: "chattar"},
		{AccountID: 4, Name: "Dan", Doing: "i Ormtornet"},
	}
	for _, c := range []struct {
		width int
		want  string
	}{
		{80, "Cia chattar · Dan i Ormtornet · Bo är borta"},
		{38, "Cia chattar · Dan i Ormtornet +1"},
		{30, "Cia chattar +2"},
		{10, "Cia ch… +2"},
	} {
		got := ansi.Strip(othersLine(online, 1, c.width))
		if got != c.want || lipgloss.Width(got) > c.width {
			t.Errorf("bredd %d: %q, ville ha %q", c.width, got, c.want)
		}
	}
	if got := othersLine(online[:1], 1, 80); got != "" {
		t.Errorf("ensam: %q", got)
	}
}
