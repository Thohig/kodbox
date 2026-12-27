package ui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"kodbox/internal/core"
	"kodbox/internal/hub"
)

type sysopMode int

const (
	sysopMenu sysopMode = iota
	sysopAccounts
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
		return hintLine(hint("↑↓", "välj"), hint("Enter", "av/på"), hint("Esc", "tillbaka"))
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
		item("K", "Konton: stäng av eller öppna"),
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
