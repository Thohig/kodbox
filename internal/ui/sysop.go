package ui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"kodbox/internal/core"
	"kodbox/internal/hub"
	"kodbox/internal/sysinfo"
)

type sysopMode int

const (
	sysopMenu sysopMode = iota
	sysopAccounts
	sysopFeatures // funktioner för det valda kontot
	sysopProjects
	sysopChannelName
	sysopChannelTopic
	sysopLog
)

// sysop är sysop-menyn: inbjudningskoder, konton, kanaler och logg.
// Skärmen visar bara det core släpper igenom; en medlem som på något
// sätt hamnade här skulle få "det där får bara sysop göra" på allt.
type sysop struct {
	env     *env
	mode    sysopMode
	message string
	good    bool

	code        string // nyskapad inbjudningskod, visas en gång
	openInvites int

	features     []core.FeatureInfo
	featureIndex int
	projects     []core.ProjectSummary
	confirmName  string // projektet som väntar på J/N för borttagning

	accounts []core.Account
	online   map[int64]bool
	selected int
	confirm  bool // väntar på J/N för avstängning

	input       textinput.Model
	channelName string

	log    []core.AuditEntry
	scroll int
}

func newSysop(e *env) *sysop {
	s := &sysop{env: e}
	s.loadMenu()
	return s
}

func (s *sysop) title() string {
	switch s.mode {
	case sysopAccounts:
		return "Sysop · Konton"
	case sysopFeatures:
		return "Sysop · Funktioner"
	case sysopProjects:
		return "Sysop · Projekt"
	case sysopChannelName, sysopChannelTopic:
		return "Sysop · Ny kanal"
	case sysopLog:
		return "Sysop · Logg"
	}
	return "Sysop"
}

func (s *sysop) hints() string {
	switch s.mode {
	case sysopAccounts:
		if s.confirm {
			return hintLine(hint("J", "ja, stäng av"), hint("N", "nej"))
		}
		if s.env.narrow() {
			return hintLine(hint("Enter", "av/på"), hint("F", "funktioner"), hint("Esc", "åter"))
		}
		return hintLine(hint("↑↓", "välj"), hint("Enter", "stäng av/öppna"), hint("F", "funktioner"), hint("Esc", "tillbaka"))
	case sysopFeatures:
		return hintLine(hint("↑↓", "välj"), hint("Enter", "av/på"), hint("Esc", "tillbaka"))
	case sysopProjects:
		if s.confirmName != "" {
			return hintLine(hint("J", "ja, ta bort"), hint("N", "nej"))
		}
		return hintLine(hint("↑↓", "välj"), hint("T", "ta bort"), hint("Esc", "tillbaka"))
	case sysopChannelName, sysopChannelTopic:
		return hintLine(hint("Enter", "fortsätt"), hint("Esc", "avbryt"))
	case sysopLog:
		return hintLine(hint("↑↓", "bläddra"), hint("Esc", "tillbaka"))
	}
	return hintLine(hint("Esc", "huvudmeny"))
}

// fail visar ett fel från core, eller bryter linjen om kontot stängts av.
func (s *sysop) fail(err error) tea.Cmd {
	var cmd tea.Cmd
	s.message, cmd = fail(err)
	s.good = false
	return cmd
}

func (s *sysop) loadMenu() tea.Cmd {
	s.mode = sysopMenu
	n, err := s.env.deps.Core.OpenInvites(s.env.account.ID)
	if err != nil {
		return s.fail(err)
	}
	s.openInvites = n
	return nil
}

func (s *sysop) loadAccounts() tea.Cmd {
	accounts, err := s.env.deps.Core.Accounts(s.env.account.ID)
	if err != nil {
		return s.fail(err)
	}
	s.accounts = accounts
	s.selected = min(s.selected, max(len(accounts)-1, 0))
	s.online = map[int64]bool{}
	for _, p := range s.env.deps.Hub.Online() {
		s.online[p.AccountID] = true
	}
	return nil
}

func (s *sysop) update(msg tea.Msg) (screen, tea.Cmd) {
	if _, ok := msg.(hub.PresenceChanged); ok && s.mode == sysopAccounts {
		return s, s.loadAccounts()
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return s, nil
	}
	switch s.mode {
	case sysopAccounts:
		return s, s.updateAccounts(key)
	case sysopFeatures:
		return s, s.updateFeatures(key)
	case sysopProjects:
		return s, s.updateProjects(key)
	case sysopChannelName, sysopChannelTopic:
		return s, s.updateChannel(key, msg)
	case sysopLog:
		return s, s.updateLog(key)
	}
	return s.updateMenu(key)
}

func (s *sysop) updateMenu(key tea.KeyPressMsg) (screen, tea.Cmd) {
	s.message = ""
	switch strings.ToLower(key.String()) {
	case "esc":
		return s, goTo(newMenu)
	case "i":
		code, err := s.env.deps.Core.CreateInvite(s.env.account.ID)
		if err != nil {
			return s, s.fail(err)
		}
		s.code = code
		return s, s.loadMenu()
	case "k":
		s.mode, s.code = sysopAccounts, ""
		return s, s.loadAccounts()
	case "p":
		s.mode, s.code, s.selected = sysopProjects, "", 0
		return s, s.loadProjects()
	case "n":
		s.mode, s.code = sysopChannelName, ""
		s.input = newInput("Kanalens namn: #", 16)
	case "g":
		s.mode, s.code, s.scroll = sysopLog, "", 0
		log, err := s.env.deps.Core.AuditLog(s.env.account.ID, 200)
		if err != nil {
			return s, s.fail(err)
		}
		s.log = log
	}
	return s, nil
}

func (s *sysop) updateAccounts(key tea.KeyPressMsg) tea.Cmd {
	if len(s.accounts) == 0 {
		s.mode = sysopMenu
		return nil
	}
	target := s.accounts[s.selected]
	if s.confirm {
		s.confirm = false
		if strings.ToLower(key.String()) != "j" {
			return nil
		}
		if err := s.env.deps.Core.DisableAccount(s.env.account.ID, target.ID, ""); err != nil {
			return s.fail(err)
		}
		s.message, s.good = target.Name+" är avstängd och utkastad.", true
		return s.loadAccounts()
	}
	s.message = ""
	switch key.String() {
	case "esc":
		return s.loadMenu()
	case "up":
		s.selected = max(s.selected-1, 0)
	case "down":
		s.selected = min(s.selected+1, len(s.accounts)-1)
	case "f", "F":
		s.mode, s.featureIndex = sysopFeatures, 0
		return s.loadFeatures()
	case "enter":
		if !target.Disabled {
			if target.ID == s.env.account.ID {
				return s.fail(core.ErrSelf)
			}
			s.confirm = true
			return nil
		}
		if err := s.env.deps.Core.EnableAccount(s.env.account.ID, target.ID); err != nil {
			return s.fail(err)
		}
		s.message, s.good = target.Name+" är öppnad igen.", true
		return s.loadAccounts()
	}
	return nil
}

func (s *sysop) loadFeatures() tea.Cmd {
	features, err := s.env.deps.Core.Features(s.env.account.ID, s.accounts[s.selected].ID)
	if err != nil {
		s.mode = sysopAccounts
		return s.fail(err)
	}
	s.features = features
	return nil
}

func (s *sysop) updateFeatures(key tea.KeyPressMsg) tea.Cmd {
	s.message = ""
	switch key.String() {
	case "esc":
		s.mode = sysopAccounts
	case "up":
		s.featureIndex = max(s.featureIndex-1, 0)
	case "down":
		s.featureIndex = min(s.featureIndex+1, len(s.features)-1)
	case "enter", "space":
		f, target := s.features[s.featureIndex], s.accounts[s.selected]
		if err := s.env.deps.Core.SetFeature(s.env.account.ID, target.ID, f.Feature, !f.Enabled); err != nil {
			return s.fail(err)
		}
		state := "avstängt"
		if !f.Enabled {
			state = "påslaget"
		}
		s.message, s.good = f.Name+" är "+state+" för "+target.Name+".", true
		return s.loadFeatures()
	}
	return nil
}

func (s *sysop) loadProjects() tea.Cmd {
	projects, err := s.env.deps.Core.AllProjects(s.env.account.ID)
	if err != nil {
		s.mode = sysopMenu
		return s.fail(err)
	}
	s.projects = projects
	s.selected = min(s.selected, max(len(projects)-1, 0))
	return nil
}

func (s *sysop) updateProjects(key tea.KeyPressMsg) tea.Cmd {
	if s.confirmName != "" {
		s.confirmName = ""
		if strings.ToLower(key.String()) != "j" || len(s.projects) == 0 {
			return nil
		}
		target := s.projects[s.selected]
		if err := s.env.deps.Core.DeleteProject(s.env.account.ID, target.ID); err != nil {
			return s.fail(err)
		}
		s.message, s.good = "Projektet "+target.Name+" är borttaget.", true
		return s.loadProjects()
	}
	s.message = ""
	switch strings.ToLower(key.String()) {
	case "esc":
		s.selected = 0
		return s.loadMenu()
	case "up":
		s.selected = max(s.selected-1, 0)
	case "down":
		s.selected = min(s.selected+1, max(len(s.projects)-1, 0))
	case "t":
		if len(s.projects) > 0 {
			s.confirmName = s.projects[s.selected].Name
		}
	}
	return nil
}

func (s *sysop) viewFeatures() string {
	target := s.accounts[s.selected]
	var b strings.Builder
	b.WriteString(styleTitle.Render("Funktioner för "+target.Name) + "\n\n")
	for i, f := range s.features {
		marker, name := "  ", fmt.Sprintf("%-23s", f.Name)
		if i == s.featureIndex {
			marker, name = styleKey.Render("› "), styleBold.Render(name)
		}
		state := styleDim.Render("av")
		if f.Enabled {
			state = styleGood.Render("på")
		}
		b.WriteString(marker + name + " " + state + "\n")
	}
	return b.String() + s.status() + "\n\n" +
		styleDim.Render(wrap("Ändringen gäller direkt, även om kontot är inne. Chatten är alltid på. GitHub, e-post och att köra kod måste också vara påslaget på servern.", s.env.width))
}

func (s *sysop) viewProjects() string {
	e := s.env
	var b strings.Builder
	title := fmt.Sprintf("%d projekt", len(s.projects))
	b.WriteString(styleTitle.Render(title) + "\n\n")
	start, end := window(len(s.projects), s.selected, max(e.bodyHeight()-6, 1))
	for i := start; i < end; i++ {
		p := s.projects[i]
		marker, name := "  ", fmt.Sprintf("%-20s", p.Name)
		if i == s.selected {
			marker, name = styleKey.Render("› "), styleBold.Render(name)
		}
		size := ""
		if e.deps.Repos != nil {
			if n, err := e.deps.Repos.Size(p.ID); err == nil {
				size = "  " + sysinfo.Size(uint64(n))
			}
		}
		b.WriteString(marker + name + " " + styleDim.Render(fmt.Sprintf("%s, %d med%s", p.Owner, p.Members, size)) + "\n")
	}
	if s.confirmName != "" {
		b.WriteString("\n" + styleKey.Render(wrap("Ta bort "+s.confirmName+" med kod, historik och kanal? Det går inte att ångra. [J/N]", e.width)))
	}
	return b.String() + s.status() + "\n\n" +
		styleDim.Render(wrap("Du ser att projekten finns och kan ta bort dem, men inte läsa dem.", e.width))
}

func (s *sysop) updateChannel(key tea.KeyPressMsg, msg tea.Msg) tea.Cmd {
	switch key.String() {
	case "esc":
		s.message = ""
		return s.loadMenu()
	case "enter":
		value := strings.TrimSpace(s.input.Value())
		if s.mode == sysopChannelName {
			if _, _, err := core.CleanName(strings.TrimPrefix(value, "#")); err != nil {
				s.input.Reset()
				return s.fail(err)
			}
			s.channelName, s.mode, s.message = value, sysopChannelTopic, ""
			s.input = newInput("Beskrivning (får vara tom): ", 60)
			return nil
		}
		ch, err := s.env.deps.Core.CreateChannel(s.env.account.ID, s.channelName, value)
		if err != nil {
			s.mode = sysopChannelName
			s.input = newInput("Kanalens namn: #", 16)
			return s.fail(err)
		}
		s.message, s.good = "Kanalen #"+ch.Name+" är skapad.", true
		return s.loadMenu()
	}
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(msg)
	return cmd
}

func (s *sysop) updateLog(key tea.KeyPressMsg) tea.Cmd {
	page := max(s.env.bodyHeight()-1, 1)
	switch key.String() {
	case "esc":
		return s.loadMenu()
	case "up":
		s.scroll--
	case "down":
		s.scroll++
	case "pgup":
		s.scroll -= page
	case "pgdown":
		s.scroll += page
	}
	s.scroll = min(max(s.scroll, 0), max(len(s.log)-page, 0))
	return nil
}

func (s *sysop) status() string {
	switch {
	case s.message == "":
		return ""
	case s.good:
		return "\n" + styleGood.Render(wrap(s.message, s.env.width))
	}
	return "\n" + styleError.Render(wrap(s.message, s.env.width))
}

func (s *sysop) view() string {
	switch s.mode {
	case sysopAccounts:
		return s.viewAccounts()
	case sysopFeatures:
		return s.viewFeatures()
	case sysopProjects:
		return s.viewProjects()
	case sysopChannelName, sysopChannelTopic:
		s.input.SetWidth(max(s.env.width-len(s.input.Prompt)-2, 5))
		return styleTitle.Render("Ny kanal") + "\n\n" + s.input.View() + "\n" + s.status()
	case sysopLog:
		return s.viewLog()
	}
	item := func(key, label string) string {
		return styleDim.Render("[") + styleKey.Render(key) + styleDim.Render("] ") + label
	}
	invites := "Skapa inbjudningskod"
	if s.openInvites > 0 {
		unused := "oanvända"
		if s.openInvites == 1 {
			unused = "oanvänd"
		}
		invites += styleDim.Render(fmt.Sprintf("  (%d %s)", s.openInvites, unused))
	}
	out := strings.Join([]string{
		item("I", invites),
		item("K", "Konton och funktioner"),
		item("P", "Projekt"),
		item("N", "Ny kanal"),
		item("G", "Logg"),
	}, "\n") + "\n"
	if s.code != "" {
		out += "\n" + "Inbjudningskod:\n" + styleKey.Render(s.code) + "\n" +
			styleDim.Render(wrap("Gäller en gång, i sju dagar. Skriv av den nu, den visas inte igen.", s.env.width)) + "\n"
	}
	return out + s.status() + "\n\n" +
		styleDim.Render(wrap("Chattrader tar du bort i chatten: skriv /radera.", s.env.width))
}

func (s *sysop) viewAccounts() string {
	room := max(s.env.bodyHeight()-4, 1)
	// Visa ett fönster av listan runt den valda raden.
	start := min(max(s.selected-room/2, 0), max(len(s.accounts)-room, 0))
	end := min(start+room, len(s.accounts))

	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", styleTitle.Render(fmt.Sprintf("%d konton", len(s.accounts))))
	for i := start; i < end; i++ {
		a := s.accounts[i]
		marker, name := "  ", fmt.Sprintf("%-16s", a.Name)
		if i == s.selected {
			marker, name = styleKey.Render("› "), styleBold.Render(name)
		}
		role := "medlem"
		if a.IsSysop() {
			role = "sysop "
		}
		state := ""
		switch {
		case a.Disabled:
			state = styleError.Render("avstängd")
		case s.online[a.ID]:
			state = styleGood.Render("inne")
		}
		b.WriteString(marker + name + " " + styleDim.Render(role) + "  " + state + "\n")
	}
	if s.confirm {
		b.WriteString("\n" + styleKey.Render(wrap("Stänga av "+s.accounts[s.selected].Name+"? Pågående sessioner bryts. [J/N]", s.env.width)))
	}
	return b.String() + s.status()
}

// auditLabels är loggens åtgärder på svenska.
var auditLabels = map[string]string{
	"account.create_sysop": "skapade sysop",
	"account.register":     "registrerade sig",
	"account.disable":      "stängde av",
	"account.enable":       "öppnade",
	"invite.create":        "skapade inbjudningskod",
	"keycode.create":       "skapade nyckelkod",
	"key.add":              "lade till nyckel",
	"key.remove":           "tog bort nyckel",
	"message.delete":       "tog bort chattrad",
	"channel.create":       "skapade kanalen",
	"secret.set":           "lade in en hemlighet på kontot",
	"secret.delete":        "tog bort en hemlighet från kontot",
	"feature.on":           "slog på en funktion för",
	"feature.off":          "stängde av en funktion för",
	"project.delete":       "tog bort projektet",
}

func (s *sysop) viewLog() string {
	if len(s.log) == 0 {
		return styleDim.Render("Loggen är tom.") + s.status()
	}
	page := max(s.env.bodyHeight()-1, 1)
	var lines []string
	for i := s.scroll; i < min(s.scroll+page, len(s.log)); i++ {
		entry := s.log[i]
		action := auditLabels[entry.Action]
		if action == "" {
			action = entry.Action
		}
		line := styleDim.Render(clock(entry.At)) + " " + styleBold.Render(entry.Actor) + " " + action
		if entry.Target != "" && entry.Target != entry.Actor {
			line += " " + entry.Target
		}
		if entry.Detail != "" {
			line += styleDim.Render(" (" + entry.Detail + ")")
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func (*sysop) position() Position { return Position{Screen: "sysop"} }
