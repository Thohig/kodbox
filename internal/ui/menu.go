package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"kodbox/internal/core"
	"kodbox/internal/hub"
)

// menuItem är en rad i huvudmenyn. En ny funktion läggs till här.
type menuItem struct {
	key   string
	label string
	open  func(*env) tea.Cmd
	sysop bool // visas bara för sysop (core kontrollerar ändå varje åtgärd)
}

func menuItems() []menuItem {
	return []menuItem{
		{key: "c", label: "Chatt", open: func(e *env) tea.Cmd { return goTo(newChat) }},
		{key: "v", label: "Vilka är inne", open: func(e *env) tea.Cmd { return goTo(newWho) }},
		{key: "n", label: "Mina nycklar", open: func(e *env) tea.Cmd { return goTo(newKeys) }},
		{key: "s", label: "Sysop", open: func(e *env) tea.Cmd { return goTo(newSysop) }, sysop: true},
		{key: "l", label: "Lägg på", open: func(e *env) tea.Cmd { return hangUp(goodbye(e)) }},
	}
}

// menu är välkomstskärmen: logotyp, "Sedan sist" och huvudmenyn.
type menu struct {
	env     *env
	news    []core.News
	online  int
	message string
}

func newMenu(e *env) *menu {
	m := &menu{env: e}
	m.reload()
	return m
}

// reload hämtar "Sedan sist" och hur många som är inne. Den läser också
// om kontot, så att en ändrad roll syns i menyn.
func (m *menu) reload() tea.Cmd {
	e := m.env
	account, err := e.deps.Core.Account(e.account.ID)
	if err == nil {
		e.account = account
		m.news, err = e.deps.Core.SinceLast(e.account.ID, 2)
	}
	m.online = len(e.deps.Hub.Online())
	if err != nil {
		var cmd tea.Cmd
		m.message, cmd = fail(err)
		return cmd
	}
	return nil
}

func (m *menu) title() string { return "Huvudmeny" }

func (m *menu) hints() string { return styleDim.Render("Välj med bokstaven inom hakparentes") }

func (m *menu) items() []menuItem {
	var items []menuItem
	for _, item := range menuItems() {
		if !item.sysop || m.env.account.IsSysop() {
			items = append(items, item)
		}
	}
	return items
}

func (m *menu) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case hub.Posted, hub.Deleted, hub.PresenceChanged, hub.ChannelsChanged, hub.AccountChanged, hub.ProjectActivity:
		return m, m.reload()
	case tea.KeyPressMsg:
		for _, item := range m.items() {
			if strings.ToLower(msg.String()) == item.key {
				return m, item.open(m.env)
			}
		}
	}
	return m, nil
}

func (m *menu) view() string {
	e := m.env
	greeting := "Välkommen, " + styleAccent.Render(e.account.Name) + "!"
	presence := "Du är ensam här just nu."
	if m.online > 1 {
		presence = fmt.Sprintf("%d inne just nu.", m.online)
	}
	if e.narrow() {
		greeting += "\n" + styleDim.Render(presence)
	} else {
		greeting += "  " + styleDim.Render(presence)
	}

	var items []string
	for _, item := range m.items() {
		items = append(items, styleDim.Render("[")+styleKey.Render(strings.ToUpper(item.key))+styleDim.Render("] ")+item.label)
	}
	menuText := strings.Join(items, "\n")
	if m.message != "" {
		menuText += "\n\n" + styleError.Render(m.message)
	}

	// Logotypen och menyn har fast höjd. "Sedan sist" får det som blir
	// över, och den stora logotypen används bara om den får plats.
	news := m.newsLines()
	logo := banner(e.width, true)
	fixed := lipgloss.Height(greeting) + lipgloss.Height(menuText) + 4 // tomrader och rubriken "Sedan sist"
	if lipgloss.Height(logo)+fixed+min(len(news), 4) > e.bodyHeight() {
		logo = banner(e.width, false)
	}
	room := max(e.bodyHeight()-lipgloss.Height(logo)-fixed, 1)
	if len(news) > room {
		news = append(news[:room-1], styleDim.Render("  … och mer i chatten"))
	}

	return logo + "\n\n" + greeting + "\n\n" +
		styleTitle.Render("Sedan sist") + "\n" + strings.Join(news, "\n") + "\n\n" + menuText
}

// newsLines är "Sedan sist" som färdiga rader: per kanal antalet nya
// rader och de senaste av dem.
func (m *menu) newsLines() []string {
	if len(m.news) == 0 {
		return []string{styleDim.Render("  Inget nytt i chatten.")}
	}
	var lines []string
	for _, n := range m.news {
		count := "nya rader"
		if n.Unread == 1 {
			count = "ny rad"
		}
		lines = append(lines, fmt.Sprintf("  %s  %s", styleAccent.Render("#"+n.Channel.Name), styleGood.Render(fmt.Sprintf("%d %s", n.Unread, count))))
		for _, msg := range n.Latest {
			lines = append(lines, "    "+styleDim.Render(clock(msg.At))+" "+styleBold.Render(msg.Author)+": "+msg.Body)
		}
	}
	return lines
}

var months = [...]string{"jan", "feb", "mar", "apr", "maj", "jun", "jul", "aug", "sep", "okt", "nov", "dec"}

// clock visar klockslaget, och datumet om det inte är i dag.
func clock(t time.Time) string {
	now := time.Now()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04")
	}
	return fmt.Sprintf("%d %s %s", t.Day(), months[t.Month()-1], t.Format("15:04"))
}
