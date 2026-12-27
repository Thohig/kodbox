package ui

import (
	"fmt"
	"slices"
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

	archive bool // visas bara när filarkivet är påslaget på servern
}

func menuItems() []menuItem {
	return []menuItem{
		{key: "c", label: "Chatt", open: func(e *env) tea.Cmd { return goTo(newChat) }},
		{key: "a", label: "Anslagstavla", open: func(e *env) tea.Cmd { return goTo(newBoard) }},
		{key: "p", label: "Projekt", open: func(e *env) tea.Cmd { return goTo(newProjects) }, feature: core.FeatureProjects},
		{key: "f", label: "Filarkiv", open: func(e *env) tea.Cmd { return goTo(newArchive) }, archive: true},
		{key: "e", label: "Post", open: func(e *env) tea.Cmd { return goTo(newMail) }, feature: core.FeatureMail},
		{key: "d", label: "Doors", open: func(e *env) tea.Cmd { return goTo(newDoors) }, feature: core.FeatureDoors},
		{key: "o", label: "Ormtornet", open: func(e *env) tea.Cmd { return goTo(newTowerHall) }, feature: core.FeatureTower},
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
	files    []core.File // nya filer i filarkivet

	// Anslagstavlan: lapparna i rutan, och de med något oläst. De olästa
	// står under "Sedan sist" när rutan inte får plats.
	notes      []core.Note
	newNotes   []core.Note
	boardShown bool

	// Chattrutan: de senaste raderna i kanalerna man ser, och vilka som
	// skriver just nu.
	chat    []core.RecentMessage
	typing  map[int64]typist
	shown   []menuItem // menyvalen som gäller för kontot just nu
	online  []hub.Presence
	message string
}

// typist är någon som skriver i chatten just nu.
type typist struct {
	name string
	at   time.Time
}

// chatBoxRows är hur många rader chattrutan visar som mest, och
// typingFor hur länge någon räknas som skrivande efter sitt senaste
// tecken.
const (
	chatBoxRows = 8
	noteBoxRows = 3
	typingFor   = 8 * time.Second
)

type menuTick struct{ owner *menu }

// init håller rutan med serverns uppgifter färsk.
func (m *menu) init() tea.Cmd {
	return tea.Tick(10*time.Second, func(time.Time) tea.Msg { return menuTick{m} })
}

func newMenu(e *env) *menu {
	m := &menu{env: e, typing: map[int64]typist{}}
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
	m.chat = nil
	if err == nil {
		m.chat, _ = e.deps.Core.RecentMessages(e.account.ID, chatBoxRows)
	}
	m.notes, m.newNotes = nil, nil
	if err == nil {
		m.notes, _ = e.deps.Core.Notes(e.account.ID)
		m.newNotes, _ = e.deps.Core.NewNotes(e.account.ID, 100)
	}
	m.files = nil
	if err == nil && e.deps.Files != nil {
		m.files, _ = e.deps.Core.NewFiles(e.account.ID, 100)
	}
	m.shown = m.shown[:0]
	for _, item := range menuItems() {
		if item.sysop && !e.account.IsSysop() {
			continue
		}
		if item.feature != "" && !e.deps.Core.Can(e.account.ID, item.feature) {
			continue
		}
		if item.archive && (e.deps.Files == nil || !e.deps.Core.FilesEnabled()) {
			continue
		}
		if item.feature == core.FeatureMail && (e.deps.Mail == nil || e.deps.Core.MailEnabled(e.account.ID) != nil) {
			continue // e-post är inte påslaget på servern
		}
		if item.feature == core.FeatureDoors && len(e.deps.Doors.List()) == 0 {
			continue // inga doors på den här servern
		}
		if item.feature == core.FeatureTower && (e.deps.Tower == nil || e.deps.Core.TowerAccess(e.account.ID) != nil) {
			continue // spelet är inte påslaget på servern
		}
		m.shown = append(m.shown, item)
	}
	m.online = e.deps.Hub.Online()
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
	case hub.Posted, hub.Deleted, hub.PresenceChanged, hub.ChannelsChanged, hub.AccountChanged, hub.ProjectActivity, hub.BoardChanged:
		return m, m.reload()
	case hub.Drafting:
		if msg.Text == "" {
			delete(m.typing, msg.Session)
		} else {
			m.typing[msg.Session] = typist{msg.Name, time.Now()}
		}
		return m, nil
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
	if len(m.online) > 1 {
		presence = fmt.Sprintf("%d inne just nu.", len(m.online))
	}
	if e.narrow() {
		greeting += "\n" + styleDim.Render(presence)
	} else {
		greeting += "  " + styleDim.Render(presence)
	}
	if others := othersLine(m.online, e.account.ID, e.width); others != "" {
		greeting += "\n" + others
	}

	var items []string
	for _, item := range m.items() {
		items = append(items, styleDim.Render("[")+styleKey.Render(strings.ToUpper(item.key))+styleDim.Render("] ")+item.label)
	}
	menuText := strings.Join(items, "\n")
	// I en bred terminal står rutorna om servern och det senaste i
	// Kodbox till höger om menyn.
	const menuWidth = 19
	m.boardShown = false
	if side := boxes(e, e.width-menuWidth); side != "" {
		beside := func(side string) string {
			return lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(menuWidth).Render(menuText), side)
		}
		plain := beside(side)
		// Under de två står vädret och anslagstavlan. I en låg terminal får
		// de inte tränga undan chatten.
		need := min(len(m.chatLines()), 3)
		add := func(extra string) bool {
			with := beside(side + "\n" + extra)
			if lipgloss.Height(with) > lipgloss.Height(plain) && m.chatRoom(greeting, with) < need {
				return false
			}
			side, plain = side+"\n"+extra, with
			return true
		}
		if w := weatherBox(e, e.width-menuWidth); w != "" {
			add(w)
		}
		// Tavlan får färre rader innan den försvinner helt.
		m.boardShown = true
		if len(m.notes) == 0 {
			// En tom tavla får inte heller tränga undan den stora logotypen.
			need = min(len(m.chatLines()), 4) + lipgloss.Height(banner(e.width, true)) - 1
		}
		for rows := max(min(len(m.notes), noteBoxRows), 1); ; rows-- {
			if rows == 0 {
				m.boardShown = false
				break
			}
			if add(box(m.boardTitle(), boardLines(m.notes, rows), e.width-menuWidth)) {
				break
			}
		}
		menuText = plain
	}
	if m.message != "" {
		menuText += "\n\n" + styleError.Render(m.message)
	}

	// I en bred terminal visas chatten i en ruta. Då står bara det som
	// inte är chatt under "Sedan sist".
	if !e.narrow() {
		if out, ok := m.viewWithChat(greeting, menuText); ok {
			return out
		}
	}

	// Logotypen och menyn har fast höjd. "Sedan sist" får det som blir
	// över, och den stora logotypen används bara om den får plats.
	news := m.newsLines(true)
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

// boardTitle är rubriken på anslagstavlans ruta.
func (m *menu) boardTitle() string {
	if n := len(m.newNotes); n > 0 {
		return fmt.Sprintf("Anslagstavlan · %d med nytt", n)
	}
	return "Anslagstavlan"
}

// chatRoom är hur många rader chattrutan får med den lilla logotypen.
func (m *menu) chatRoom(greeting, menuText string) int {
	other := 0
	if news := m.newsLines(false); len(news) > 0 {
		other = len(news) + 2
	}
	// Rubrik, hälsning, ruta och meny, med en tomrad mellan varje.
	return m.env.bodyHeight() - 1 - lipgloss.Height(greeting) - lipgloss.Height(menuText) - other - 3 - 2
}

// viewWithChat är huvudmenyn med chattrutan. Ryms inte rutan med minst
// en rad är svaret falskt, och den vanliga menyn visas.
func (m *menu) viewWithChat(greeting, menuText string) (string, bool) {
	e := m.env
	other := ""
	if news := m.newsLines(false); len(news) > 0 {
		other = styleTitle.Render("Sedan sist") + "\n" + strings.Join(news, "\n") + "\n\n"
	}
	// Rubrik, hälsning, ruta och meny, med en tomrad mellan varje.
	fixed := lipgloss.Height(greeting) + lipgloss.Height(menuText) + strings.Count(other, "\n") + 3 + 2
	lines := m.chatLines()
	logo := banner(e.width, true)
	room := e.bodyHeight() - lipgloss.Height(logo) - fixed
	if room < min(len(lines), 4) {
		logo = banner(e.width, false)
		room = e.bodyHeight() - lipgloss.Height(logo) - fixed
	}
	if room < 1 {
		return "", false
	}
	if len(lines) > room {
		lines = lines[len(lines)-room:] // de senaste står kvar
	}
	// Programkörningar visas inte i rutan och räknas därför inte här.
	unread := 0
	for _, n := range m.news {
		unread += n.Unread - n.Runs
	}
	title := "Sedan sist i chatten"
	switch {
	case unread == 0:
		title += " · inget nytt"
	case unread == 1:
		title += " · 1 oläst"
	default:
		title += fmt.Sprintf(" · %d olästa", unread)
	}
	return logo + "\n\n" + greeting + "\n\n" + box(title, lines, e.width) + "\n\n" + other + menuText, true
}

// chatLines är chattrutans rader: de senaste raderna i kanalerna, och
// sist vilka som skriver just nu.
func (m *menu) chatLines() []string {
	var lines []string
	for _, msg := range m.chat {
		dot := "  "
		if msg.Unread {
			dot = styleGood.Render("● ")
		}
		lines = append(lines, dot+styleDim.Render(clock(msg.At))+" "+styleAccent.Render("#"+msg.Channel)+" "+plainMessage(msg.Message))
	}
	if len(lines) == 0 {
		lines = append(lines, styleDim.Render("  Här är det tyst. Tryck C och skriv något."))
	}
	var names []string
	for session, t := range m.typing {
		if time.Since(t.at) > typingFor {
			delete(m.typing, session)
			continue
		}
		if !slices.Contains(names, t.name) {
			names = append(names, t.name)
		}
	}
	if len(names) > 0 {
		slices.Sort(names)
		lines = append(lines, styleDim.Render("  "+strings.Join(names, ", ")+" skriver ..."))
	}
	return lines
}

// newsLines är "Sedan sist" som färdiga rader: per kanal antalet nya
// rader och de senaste av dem.
//
// Med chat falskt är kanalerna inte med, för då visas de i chattrutan,
// och det blir inga rader alls om inget annat är nytt.
func (m *menu) newsLines(chat bool) []string {
	var channels []core.News
	for _, n := range m.news {
		if n.Unread -= n.Runs; chat && n.Unread > 0 {
			channels = append(channels, n)
		}
	}
	notes := m.newNotes
	if m.boardShown {
		notes = nil
	}
	if len(channels) == 0 && len(m.projects) == 0 && len(m.files) == 0 && len(notes) == 0 {
		if !chat {
			return nil
		}
		return []string{styleDim.Render("  Inget nytt.")}
	}
	var lines []string
	for _, n := range channels {
		count := "nya rader"
		if n.Unread == 1 {
			count = "ny rad"
		}
		lines = append(lines, fmt.Sprintf("  %s  %s", styleAccent.Render("#"+n.Channel.Name), styleGood.Render(fmt.Sprintf("%d %s", n.Unread, count))))
		for _, msg := range n.Latest {
			lines = append(lines, "    "+styleDim.Render(clock(msg.At))+" "+plainMessage(msg))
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
	if n := len(notes); n > 0 {
		count := "lappar med nytt"
		if n == 1 {
			count = "lapp med nytt"
		}
		lines = append(lines, fmt.Sprintf("  %s  %s", styleAccent.Render("Anslagstavlan"), styleGood.Render(fmt.Sprintf("%d %s", n, count))))
		lines = append(lines, "    "+styleDim.Render(clock(notes[0].Active))+" "+styleBold.Render(notes[0].Author)+": "+notes[0].Title)
	}
	if n := len(m.files); n > 0 {
		count := "nya filer"
		if n == 1 {
			count = "ny fil"
		}
		lines = append(lines, fmt.Sprintf("  %s  %s", styleAccent.Render("Filarkivet"), styleGood.Render(fmt.Sprintf("%d %s", n, count))))
		f := m.files[0]
		lines = append(lines, "    "+styleDim.Render(clock(f.At))+" "+styleBold.Render(f.Uploader)+": "+strings.TrimPrefix(f.Path(), "/"))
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
