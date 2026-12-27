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

	// feature: visas bara för den som har funktionen påslagen. Även det
	// kontrollerar core vid varje åtgärd.
	feature core.Feature
}

func menuItems() []menuItem {
	return []menuItem{
		{key: "c", label: "Chatt", open: func(e *env) tea.Cmd { return goTo(newChat) }},
		{key: "p", label: "Projekt", open: func(e *env) tea.Cmd { return goTo(newProjects) }, feature: core.FeatureProjects},
		{key: "e", label: "Post", open: func(e *env) tea.Cmd { return goTo(newMail) }, feature: core.FeatureMail},
		{key: "d", label: "Doors", open: func(e *env) tea.Cmd { return goTo(newDoors) }, feature: core.FeatureDoors},
		{key: "v", label: "Vilka är inne", open: func(e *env) tea.Cmd { return goTo(newWho) }},
		{key: "n", label: "Mina nycklar", open: func(e *env) tea.Cmd { return goTo(newKeys) }},
		{key: "i", label: "Info", open: func(e *env) tea.Cmd { return goTo(newInfo) }},
		{key: "s", label: "Sysop", open: func(e *env) tea.Cmd { return goTo(newSysop) }, sysop: true},
		{key: "l", label: "Lägg på", open: func(e *env) tea.Cmd { return hangUp(goodbye(e)) }},
	}
}

// menu är välkomstskärmen: logotyp, "Sedan sist" och huvudmenyn.
type menu struct {
	env      *env
	news     []core.News
	projects []core.ProjectNews
	shown    []menuItem // menyvalen som gäller för kontot just nu
	online   int
	message  string
}

type menuTick struct{ owner *menu }

// init håller rutan med serverns uppgifter färsk.
func (m *menu) init() tea.Cmd {
	return tea.Tick(10*time.Second, func(time.Time) tea.Msg { return menuTick{m} })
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
	if err == nil {
		m.projects, err = e.deps.Core.ProjectsSinceLast(e.account.ID, 1)
	}
	m.shown = m.shown[:0]
	for _, item := range menuItems() {
		if item.sysop && !e.account.IsSysop() {
			continue
		}
		if item.feature != "" && !e.deps.Core.Can(e.account.ID, item.feature) {
			continue
		}
		if item.feature == core.FeatureMail && (e.deps.Mail == nil || e.deps.Core.MailEnabled(e.account.ID) != nil) {
			continue // e-post är inte påslaget på servern
		}
		if item.feature == core.FeatureDoors && len(e.deps.Doors.List()) == 0 {
			continue // inga doors på den här servern
		}
		m.shown = append(m.shown, item)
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

func (m *menu) items() []menuItem { return m.shown }

func (m *menu) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case hub.Posted, hub.Deleted, hub.PresenceChanged, hub.ChannelsChanged, hub.AccountChanged, hub.ProjectActivity:
		return m, m.reload()
	case menuTick:
		if msg.owner == m {
			return m, m.init()
		}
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
	// I en bred terminal står rutorna om servern och det senaste i
	// Kodbox till höger om menyn.
	const menuWidth = 19
	if side := boxes(e, e.width-menuWidth); side != "" {
		menuText = lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(menuWidth).Render(menuText), side)
	}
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
		news = append(news[:room-1], styleDim.Render("  … och mer"))
	}

	return logo + "\n\n" + greeting + "\n\n" +
		styleTitle.Render("Sedan sist") + "\n" + strings.Join(news, "\n") + "\n\n" + menuText
}

// newsLines är "Sedan sist" som färdiga rader: per kanal antalet nya
// rader och de senaste av dem.
func (m *menu) newsLines() []string {
	if len(m.news) == 0 && len(m.projects) == 0 {
		return []string{styleDim.Render("  Inget nytt.")}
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
	for _, n := range m.projects {
		count := "nya händelser i koden"
		if n.Unseen == 1 {
			count = "ny händelse i koden"
		}
		lines = append(lines, fmt.Sprintf("  %s  %s", styleAccent.Render(n.Project.Name), styleGood.Render(fmt.Sprintf("%d %s", n.Unseen, count))))
		for _, ev := range n.Latest {
			lines = append(lines, "    "+eventLine(ev))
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
