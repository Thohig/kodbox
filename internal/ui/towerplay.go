package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"kodbox/internal/hub"
	"kodbox/internal/ormtornet"
)

// towerPlay är ett torn i Ormtornet: lobbyn, vandringen och slutet. Den
// visar det tornet skickar och skickar de drag man väljer. Reglerna finns
// bara i tornet.
type towerPlay struct {
	env   *env
	play  *ormtornet.Play
	tower ormtornet.Tower

	st       ormtornet.State
	got      bool      // tornet har svarat med ett läge
	deadline time.Time // när rundan, eller nedräkningen i lobbyn, är slut
	lost     bool      // förbindelsen är bruten och försöks igen
	ended    string    // varför det inte går att vara kvar

	room        ormtornet.RoomSeen // rummet man står i
	changed     ormtornet.Text     // det som ändrades där medan man stod kvar
	answer      ormtornet.Text     // svaret på ett drag som inte blev av
	answerRound int
	round       ormtornet.Round  // vad som hände i den senaste rundan
	cards       []ormtornet.Card // kort som har kommit utanför rundan
	big         []ormtornet.Shown
	notices     []ormtornet.Text
	stay        ormtornet.Text // besked som gäller tills vidare
	noticeRound int

	scroll  int // första raden i panelen, när den inte ryms
	page    int
	class   int // markerad klass i lobbyn
	over    *pages
	overAsk bool // de tidigare rundorna är på väg
	end     *pages
	last    *pages // slutet av förra vandringen, att läsa i lobbyn
	won     string // vem som vann den vandring som senast tog slut
	toLobby bool   // Enter har tryckts en gång i slutet
	message string
	leaving bool // Esc har tryckts en gång
}

type (
	towerEvent struct {
		play  *ormtornet.Play
		event any
		open  bool
	}
	playTick   struct{ owner *towerPlay }
	replayTick struct {
		owner  *towerPlay
		replay *towerReplay
	}
)

func enterTower(e *env, t ormtornet.Tower) *towerPlay {
	if e.seat.Who.Mark == "" {
		e.seat.Who = ormtornet.NewWanderer()
	}
	if t.Name == "" && t.Code == e.seat.Code {
		t.Name = ormtornet.Text(e.seat.Name)
	}
	e.seat.Code, e.seat.Key, e.seat.Name, e.seat.Inside = t.Code, t.Key, string(t.Name), true
	return &towerPlay{env: e, tower: t, play: e.deps.Tower.Enter(t, e.seat.Who)}
}

func (p *towerPlay) init() tea.Cmd { return tea.Batch(p.next(), p.tick()) }

// next väntar på nästa händelse från tornet.
func (p *towerPlay) next() tea.Cmd {
	play := p.play
	return func() tea.Msg {
		event, open := <-play.Events()
		return towerEvent{play, event, open}
	}
}

// tick räknar ner klockan.
func (p *towerPlay) tick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return playTick{p} })
}

func (p *towerPlay) close() { p.play.Close() }

func (p *towerPlay) position() Position {
	seat := p.env.seat
	return Position{Screen: "ormtornet", Tower: &seat}
}

func (p *towerPlay) title() string {
	if p.over != nil {
		return p.over.name
	}
	if p.tower.Name == "" {
		return "Ormtornet"
	}
	return "Ormtornet, " + string(p.tower.Name)
}

func (p *towerPlay) hints() string {
	switch {
	case p.over != nil:
		return p.over.hints("tillbaka")
	case p.ended != "" || !p.got:
		return hintLine(hint("Esc", "salen"))
	case p.st.Phase == ormtornet.PhaseLobby:
		return hintLine(hint("Enter", "redo"), hint("↑↓", "klass"), hint("Mellanslag", "önska"), hint("+-", "AI"), hint("B", "boken"), hint("Esc", "salen"))
	case p.st.Phase == ormtornet.PhaseEnd && p.end.replay() != nil:
		return p.end.hints("salen")
	case p.st.Phase == ormtornet.PhaseEnd:
		return hintLine(hint("Enter", "till lobbyn"), hint("←→", "flik"), hint("↑↓", "bläddra"), hint("Esc", "salen"))
	case len(p.big) > 0:
		return hintLine(hint("Enter", "lägg undan kortet"))
	}
	hints := []string{hint("pilar", "gå")}
	if p.st.Fight != nil {
		hints = append(hints, hint("A", "anfall"), hint("Mellanslag", "gard"))
	} else {
		hints = append(hints, hint("Mellanslag", "vänta"), hint("S", "ta"))
	}
	// Resten av tangenterna nämns i panelen när de går att använda.
	return hintLine(append(hints, hint("D", "drick"), hint("V", "väska"), hint("L", "rundor"), hint("Esc", "lämna"))...)
}

func (p *towerPlay) update(msg tea.Msg) (screen, tea.Cmd) {
	e := p.env
	switch msg := msg.(type) {
	case towerEvent:
		if msg.play != p.play || !msg.open {
			return p, nil
		}
		p.receive(msg.event)
		return p, p.next()
	case playTick:
		if msg.owner == p {
			return p, p.tick()
		}
	case replayTick:
		if msg.owner == p {
			msg.replay.ticking = false
			if msg.replay == p.shownReplay() {
				msg.replay.advance()
			}
			return p, p.playReplay()
		}
	case bookLoaded:
		if msg.owner != screen(p) {
			return p, nil
		}
		p.message = ""
		if msg.err != nil {
			p.message = capitalizeFirst(msg.err.Error()) + "."
		} else {
			p.over = bookPages(msg.book)
		}
	case hub.AccountChanged:
		if err := e.deps.Core.TowerAccess(e.account.ID); err != nil {
			return p, goTo(newMenu)
		}
	case tea.KeyPressMsg:
		cmd := p.key(msg)
		return p, tea.Batch(cmd, p.playReplay())
	}
	return p, nil
}

// shownReplay är reprisen när den syns, annars nil.
func (p *towerPlay) shownReplay() *towerReplay {
	switch {
	case p.over != nil:
		return p.over.replay()
	case p.ended == "" && p.got && p.st.Phase == ormtornet.PhaseEnd:
		return p.end.replay()
	}
	return nil
}

// playReplay ser till att reprisen går vidare så länge den syns och spelas.
func (p *towerPlay) playReplay() tea.Cmd {
	r := p.shownReplay()
	if r == nil || !r.playing || r.ticking {
		return nil
	}
	r.ticking = true
	return tea.Tick(replayPace, func(time.Time) tea.Msg { return replayTick{p, r} })
}

// receive tar emot en händelse från tornet.
func (p *towerPlay) receive(event any) {
	switch event := event.(type) {
	case ormtornet.State:
		p.newState(event)
	case ormtornet.RoomSeen:
		if event.Stayed {
			p.changed = ""
			if event.Here != event.Now {
				p.changed = event.Here
			}
			p.room.Here, p.room.Heard = event.Now, event.Heard
		} else {
			p.room, p.changed = event, ""
		}
	case ormtornet.Round:
		p.scroll = 0
		p.round, p.cards, p.big = event, nil, nil
		p.round.Cards = nil
		for _, c := range event.Cards {
			if c.Big {
				p.big = append(p.big, ormtornet.Shown{Card: c, Big: true})
			} else {
				p.round.Cards = append(p.round.Cards, c)
			}
		}
	case ormtornet.Shown:
		if event.Big {
			p.big = append(p.big, event)
		} else {
			p.cards = append(p.cards, event.Card)
		}
	case ormtornet.Answer:
		p.answer, p.answerRound = event.Text, p.st.Round
		if event.Next {
			p.answerRound++
		}
	case ormtornet.Notice:
		if event.Stay {
			p.stay = event.Text
		} else if event.Text != "" {
			p.notices = append(p.notices, event.Text)
			p.notices = p.notices[max(len(p.notices)-5, 0):]
			p.noticeRound = p.st.Round
		}
	case ormtornet.Journey:
		if p.overAsk {
			p.overAsk = false
			p.over = &pages{name: "Tidigare rundor", tabs: []page{journeyPage(event, true)}}
		}
	case ormtornet.Lost:
		p.lost = true
	case ormtornet.Ended:
		p.ended, p.over = event.Reason, nil
		// Tornet släpper inte in en igen, så salen ska inte bjuda dit.
		p.env.seat.Code, p.env.seat.Inside = "", false
	}
}

func (p *towerPlay) newState(st ormtornet.State) {
	before := p.st
	if !p.got || before.Phase != st.Phase {
		if p.end != nil {
			p.last = p.end
			p.last.name = "Förra vandringen"
		}
		p.toLobby = false
		p.over, p.end, p.leaving, p.overAsk, p.message = nil, nil, false, false, ""
		switch st.Phase {
		case ormtornet.PhaseLobby:
			p.room, p.changed, p.round, p.cards, p.big = ormtornet.RoomSeen{}, "", ormtornet.Round{}, nil, nil
			if p.got {
				p.notices = nil
			}
		case ormtornet.PhasePlay:
			p.notices = nil
		}
	}
	if st.Phase == ormtornet.PhaseEnd && p.end == nil {
		p.end, p.won = endPages(st), winnerText(st)
	}
	p.st, p.got, p.lost = st, true, false
	p.deadline = time.Now().Add(time.Duration(st.DeadlineMs) * time.Millisecond)
	if st.Lobby != nil && st.Lobby.Tower != "" {
		p.tower.Name = st.Lobby.Tower
		p.env.seat.Name = string(st.Lobby.Tower)
	}
	if me, ok := st.Me(); ok {
		p.env.seat.Who.Name = string(me.Name)
	}
	p.class = min(p.class, max(len(st.Offer)-1, 0))
}

func (p *towerPlay) key(msg tea.KeyPressMsg) tea.Cmd {
	key := strings.ToLower(msg.String())
	if p.over != nil {
		if key == "esc" || key == "q" {
			p.over = nil
		} else {
			p.over.update(msg, p.env.bodyHeight())
		}
		return nil
	}
	if p.ended != "" || !p.got {
		if key == "esc" || key == "q" || key == "enter" {
			return p.leave()
		}
		return nil
	}
	if key == "b" {
		p.message = "Bläddrar fram boken ..."
		return loadBook(p.env, p, p.tower)
	}
	p.message = ""
	switch p.st.Phase {
	case ormtornet.PhaseLobby:
		return p.lobbyKey(key)
	case ormtornet.PhaseEnd:
		again := p.toLobby
		p.toLobby = false
		switch key {
		case "enter":
			// Den sista rösten tar bort slutet för alla, så ett Enter som
			// var tänkt för vandringen ska inte räknas.
			if again {
				p.play.Ready()
			}
			p.toLobby = !again
		case "esc", "q":
			return p.leave()
		default:
			p.end.update(msg, p.endRows())
		}
		return nil
	}
	return p.playKey(key)
}

func (p *towerPlay) lobbyKey(key string) tea.Cmd {
	switch key {
	case "enter":
		p.play.Ready()
	case "esc", "q":
		return p.leave()
	case "r":
		if p.last != nil {
			p.over = p.last
		}
	case "up", "k":
		p.class = max(p.class-1, 0)
	case "down", "j":
		p.class = min(p.class+1, max(len(p.st.Offer)-1, 0))
	case "space", "w":
		if p.class < len(p.st.Offer) {
			if c := p.st.Offer[p.class]; c.Mine {
				p.play.Wish("")
			} else {
				p.play.Wish(c.ID)
			}
		}
	case "+", "-":
		if l := p.st.Lobby; l != nil && l.VoteAI {
			n := l.AI + 1
			if key == "-" {
				n = l.AI - 1
			}
			p.play.VoteAI(min(max(n, 0), l.MaxAI))
		}
	}
	return nil
}

func (p *towerPlay) playKey(key string) tea.Cmd {
	me, _ := p.st.Me()
	switch key {
	case "pgdown":
		p.scroll += max(p.page, 1)
		return nil
	case "pgup":
		p.scroll = max(p.scroll-max(p.page, 1), 0)
		return nil
	}
	leaving := p.leaving
	p.leaving = false
	if len(p.big) > 0 {
		p.big = p.big[1:]
		if key == "enter" || key == "esc" {
			return nil // tangenten la bara undan kortet
		}
	}
	switch key {
	case "esc", "q":
		if leaving || me.Status != ormtornet.StatusIn {
			return p.leave()
		}
		p.leaving = true
		return nil
	case "v":
		p.over = bagPages(p.st)
		return nil
	case "l":
		// Den döda får inte bläddra förrän i slutet, som på webben.
		if me.Status != ormtornet.StatusDead {
			p.overAsk = true
			p.play.AskJourney()
		}
		return nil
	}
	act, ok := map[string]string{
		"up": ormtornet.ActNorth, "right": ormtornet.ActEast, "down": ormtornet.ActSouth, "left": ormtornet.ActWest,
		"space": ormtornet.ActWait, "a": ormtornet.ActAttack, "s": ormtornet.ActTake, "d": ormtornet.ActDrink,
	}[key]
	if key == "t" && p.st.Pull != "" {
		act, ok = ormtornet.ActPull, true
	}
	if ok && me.Status == ormtornet.StatusIn && !p.lost {
		p.answer = ""
		p.play.Act(act)
	}
	return nil
}

// leave går till salen. Vandraren finns kvar i tornet en stund, och i
// salen går det att gå tillbaka.
func (p *towerPlay) leave() tea.Cmd {
	p.env.seat.Inside = false
	return goTo(newTowerHall)
}

func (p *towerPlay) view() string {
	e := p.env
	switch {
	case p.ended != "":
		return "\n" + styleError.Render(wrap(capitalizeFirst(p.ended), e.width)) + "\n\n" + styleDim.Render("Tryck Esc för att gå till salen.")
	case p.over != nil:
		return p.over.view(e.width, e.bodyHeight())
	case !p.got && p.lost:
		return "\n" + styleError.Render(wrap("Tornet svarar inte. Försöker igen ...", e.width))
	case !p.got:
		return "\n" + styleDim.Render("Går mot tornet ...")
	case p.st.Phase == ormtornet.PhaseLobby:
		return p.viewLobby()
	case p.st.Phase == ormtornet.PhaseEnd:
		return p.viewEnd()
	}
	return p.viewPlay()
}

// seconds är tiden som är kvar, eller tomt utan nedräkning.
func (p *towerPlay) seconds() string {
	if p.st.DeadlineMs <= 0 {
		return ""
	}
	left := time.Until(p.deadline)
	if p.st.Paused {
		left = time.Duration(p.st.DeadlineMs) * time.Millisecond
	}
	return fmt.Sprintf("%d s", max(int((left+time.Second-1)/time.Second), 0))
}

// notice är raden för det som är viktigast att veta just nu, eller tom.
func (p *towerPlay) notice() string {
	switch {
	case p.lost:
		return styleError.Render("Förbindelsen till tornet bröts. Försöker igen ...")
	case p.leaving:
		return styleError.Render("Tryck Esc igen för att lämna. Efter två rundor tar AI:n över, tills du kommer tillbaka.")
	case p.message != "":
		return styleDim.Render(p.message)
	case p.stay != "":
		return styleError.Render(string(p.stay))
	case len(p.notices) > 0 && p.st.Phase == ormtornet.PhasePlay && p.st.Round <= p.noticeRound+1:
		return styleGood.Render(string(p.notices[len(p.notices)-1]))
	}
	return ""
}

// votes är hur många av människorna som är redo.
func (p *towerPlay) votes() string {
	ready, humans := 0, 0
	for _, w := range p.st.Players {
		if !w.Bot && w.Online {
			humans++
			if w.Ready {
				ready++
			}
		}
	}
	return fmt.Sprintf("%d av %d redo", ready, humans)
}

func (p *towerPlay) viewLobby() string {
	e, st := p.env, p.st
	head := styleTitle.Render("Vid tornets fot")
	if l := st.Lobby; l != nil {
		head += styleDim.Render(fmt.Sprintf("  %d × %d rum · solen räcker %d rundor", st.Size, st.Size, l.SunRounds))
	}
	state := p.votes()
	if s := p.seconds(); s != "" {
		state += " · vandringen börjar om " + s
	}
	me, _ := st.Me()
	if me.Ready {
		state = styleGood.Render("Du är redo. ") + state
	} else {
		state = "Tryck Enter när du är redo. " + state
	}
	top := head + "\n" + state
	if n := p.notice(); n != "" {
		top += "\n" + n
	}
	if p.last != nil {
		top += "\n" + styleDim.Render("Förra vandringen: ") + p.won + " " + styleKey.Render("R") + styleDim.Render(" visar den igen.")
	}
	lines := append(strings.Split(wrap(top, e.width), "\n"), "")
	for _, w := range st.Players {
		mark := styleDim.Render("○ ")
		if w.Ready || w.Bot {
			mark = styleGood.Render("● ")
		}
		name := string(w.Name)
		switch {
		case w.ID == st.You:
			name = styleAccent.Render(name) + styleDim.Render(" (du)")
		case w.Bot:
			name = styleDim.Render(name + " (AI)")
		}
		lines = append(lines, mark+name)
	}
	if len(st.Offer) > 0 {
		lines = append(lines, "", styleTitle.Render("Önska en klass"))
		// Listan får det som blir över när den markerade klassens text och
		// det senaste beskedet har fått plats.
		about := strings.Split(wrap(classText(st.Offer[p.class]), e.width), "\n")
		room := max(e.bodyHeight()-len(lines)-len(about)-1, 1)
		start, end := window(len(st.Offer), p.class, room)
		for i := start; i < end; i++ {
			c := st.Offer[i]
			line := "  " + string(c.Name)
			if i == p.class {
				line = styleKey.Render("› ") + styleBold.Render(string(c.Name))
			}
			if c.Mine {
				line += styleGood.Render("  din önskan")
			}
			if others := c.Wished; others > 1 || others == 1 && !c.Mine {
				line += styleDim.Render(fmt.Sprintf("  önskas av %d", others))
			}
			lines = append(lines, line)
		}
		lines = append(lines, "")
		lines = append(lines, about...)
	}
	for _, n := range p.notices {
		if len(lines) < e.bodyHeight() {
			lines = append(lines, styleDim.Render(string(n)))
		}
	}
	return strings.Join(lines, "\n")
}

func (p *towerPlay) viewEnd() string {
	e := p.env
	state := "Enter för att gå vidare till lobbyn. "
	if me, _ := p.st.Me(); me.Ready {
		state = styleGood.Render("Du vill till lobbyn. ")
	}
	state += styleDim.Render(p.votes())
	if s := p.seconds(); s != "" {
		state += styleDim.Render(" · om " + s)
	}
	if p.toLobby {
		state = styleKey.Render("Tryck Enter igen för att gå till lobbyn.")
	}
	if n := p.notice(); n != "" {
		state = n
	}
	// Vinnaren står överst, vilken flik man än läser.
	rows := p.endRows()
	body := p.end.view(e.width, rows)
	return p.wonLine() + "\n" + body + strings.Repeat("\n", max(rows-lipgloss.Height(body), 0)) + "\n\n" + state
}

func (p *towerPlay) wonLine() string { return wrap(p.won, p.env.width) }

// endRows är raderna för flikarna i slutet: under vinnaren, och över
// raden om lobbyn.
func (p *towerPlay) endRows() int { return p.env.bodyHeight() - 2 - lipgloss.Height(p.wonLine()) }

func (p *towerPlay) viewPlay() string {
	e, st := p.env, p.st
	top := p.sun() + "\n" + p.notice()
	rows := e.bodyHeight() - 2
	if e.narrow() {
		// Kartan får knappt hälften, och resten blir text.
		half := max(rows*2/5, 3)
		body := towerMap(st, e.width, half)
		if len(p.big) > 0 {
			body = strings.Split(bigCard(p.big[0], e.width), "\n")
		}
		return top + "\n" + strings.Join(append(body, p.fitPanel(p.panel(e.width), rows-len(body))...), "\n")
	}
	mapWidth := min(4*st.Size+1, e.width-32)
	left := towerMap(st, mapWidth, rows)
	if len(p.big) > 0 {
		left = strings.Split(bigCard(p.big[0], mapWidth), "\n")
	}
	panel := p.fitPanel(p.panel(e.width-mapWidth-3), rows)
	return top + "\n" + lipgloss.JoinHorizontal(lipgloss.Top,
		lipgloss.NewStyle().Width(mapWidth+1).Render(strings.Join(left, "\n")),
		styleDim.Render(strings.TrimSuffix(strings.Repeat("│\n", rows), "\n")), " ",
		strings.Join(panel, "\n"))
}

// fitPanel ger de rader av panelen som får plats, från dit man har
// bläddrat med PgDn.
func (p *towerPlay) fitPanel(panel []string, rows int) []string {
	rows = max(rows, 2)
	if len(panel) <= rows {
		p.scroll = 0
		return panel
	}
	p.scroll = min(p.scroll, len(panel)-rows+1)
	p.page = rows - 2
	end := p.scroll + rows - 1
	more := "… PgDn visar mer"
	if end >= len(panel) {
		more = "… PgUp till början"
	}
	return append(panel[p.scroll:end:end], styleDim.Render(more))
}

// sun är solmätaren, rundan och tiden som är kvar att välja.
func (p *towerPlay) sun() string {
	st := p.st
	const width = 20
	full := 0
	if st.SunMax > 0 {
		full = min(max((st.Sun*width+st.SunMax-1)/st.SunMax, 0), width)
	}
	style := styleKey
	if st.Sun <= 5 {
		style = styleError
	}
	bar := style.Render(strings.Repeat("█", full)) + styleDim.Render(strings.Repeat("░", width-full))
	line := fmt.Sprintf(" %d/%d", st.Sun, st.SunMax)
	if !p.env.narrow() {
		line = styleDim.Render("Sol ") + bar + line + styleDim.Render("   Runda ") + fmt.Sprint(st.Round) + styleDim.Render("   Tid ")
	} else {
		line = styleDim.Render("Sol") + line + styleDim.Render(" · runda ") + fmt.Sprint(st.Round) + styleDim.Render(" · ")
	}
	if st.Paused {
		return line + "pausad"
	}
	return line + p.seconds()
}

var actNames = map[string]string{
	ormtornet.ActNorth: "gå norrut", ormtornet.ActEast: "gå österut", ormtornet.ActSouth: "gå söderut", ormtornet.ActWest: "gå västerut",
	ormtornet.ActWait: "vänta", ormtornet.ActTake: "ta", ormtornet.ActPull: "dra tillbaka", ormtornet.ActDrink: "drick", ormtornet.ActAttack: "anfall",
}

var hitNames = map[string]string{"latt": "lätt", "ibland": "ibland", "sallan": "sällan"}

// panel är allt i text: vandraren, läget, rummet och rundans kort, med det
// man behöver för att välja sitt drag överst.
func (p *towerPlay) panel(width int) []string {
	st := p.st
	me, _ := st.Me()
	var out []string
	add := func(text string) { out = append(out, strings.Split(wrap(text, width), "\n")...) }

	name := string(me.Name)
	if st.Class != nil {
		name = string(st.Class.Name)
	}
	if !p.env.narrow() {
		add(styleAccent.Render(name))
	}
	life := fmt.Sprintf("%d/%d", st.HP, st.MaxHP)
	if st.HP <= 2 {
		life = styleError.Render(life)
	}
	if p.env.narrow() {
		add(fmt.Sprintf("Liv %s  Guld %d  Dryck %d  K%d F%d", life, max(me.Treasure, 0), st.Potions, st.Attack, st.Defence))
	} else {
		add(fmt.Sprintf("Liv %s  Guld %d  Drycker %d", life, max(me.Treasure, 0), st.Potions))
		add(fmt.Sprintf("Kraft %d  Försvar %d", st.Attack, st.Defence))
	}
	var items []ormtornet.Text
	for _, it := range st.Items {
		items = append(items, it.Name)
	}
	if len(items) > 0 {
		add(styleDim.Render("Väska: ") + joinText(", ", items...))
	}
	var conditions []string
	for _, c := range []struct {
		n    int
		name string
	}{{st.Stuck, "fast"}, {st.Cellar, "i källarvalven"}, {st.Poison, "förgiftad"}, {st.Dark, "mörker"},
		{st.Gaze, "ormens blick"}, {st.Bounty, "det klingande guldet"}, {st.Whetted, "slipad"}, {st.Skin, "ormskinnet"}} {
		if c.n > 0 {
			conditions = append(conditions, fmt.Sprintf("%s %d", c.name, c.n))
		}
	}
	if len(conditions) > 0 {
		add(styleError.Render(strings.Join(conditions, " · ")))
	}

	add("")
	p.now(me, add)

	if len(p.round.Cards)+len(p.round.Lines)+len(p.cards) > 0 {
		add("")
		add(styleTitle.Render(fmt.Sprintf("Runda %d", p.round.Round)))
		for _, c := range append(p.round.Cards[:len(p.round.Cards):len(p.round.Cards)], p.cards...) {
			add(cardText(c))
		}
		for _, l := range p.round.Lines {
			add("· " + string(l.Text))
		}
	}
	if room := joinText(" ", p.room.Text, p.room.Here); room != "" && me.Status == ormtornet.StatusIn {
		add("")
		add(styleTitle.Render("Rummet"))
		add(room)
		if p.changed != "" {
			add(styleKey.Render(string(p.changed)))
		}
		if p.room.Heard != "" {
			add(styleDim.Render(string(p.room.Heard)))
		}
	}
	return out
}

// now är läget just nu: draget, striden och det som går att göra här.
func (p *towerPlay) now(me ormtornet.Player, add func(string)) {
	st := p.st
	switch me.Status {
	case ormtornet.StatusDead:
		add("Du är död och väntar på slutet.")
		return
	case ormtornet.StatusOut:
		add(fmt.Sprintf("Du är ute med %d guld och väntar på de andra.", max(me.Treasure, 0)))
		return
	case ormtornet.StatusIn:
	default:
		add("Väntar på nästa vandring.")
		return
	}
	switch {
	case p.answer != "" && p.answerRound == st.Round:
		add(styleError.Render(string(p.answer)))
	case me.AI:
		add("Tornet styr dina steg. Välj ett drag så tar du tillbaka dem.")
	case st.Cellar > 0:
		add("Du letar dig fram i källarvalven.")
	case st.Action != "":
		add(styleGood.Render("Drag: "+actNames[st.Action]) + styleDim.Render(" · väntar på de andra"))
	default:
		add(styleKey.Render("Välj ditt drag"))
	}
	if st.Fight != nil {
		foe, life := st.Foe, ""
		for _, m := range st.Monsters {
			if m.X == me.X && m.Y == me.Y {
				foe, life = m.Name, fmt.Sprintf(" (liv %d/%d)", m.HP, m.MaxHP)
			}
		}
		line := styleError.Render("Strid: "+string(foe)) + life
		if st.Fight.You != "" {
			line += ". Du träffar " + hitNames[st.Fight.You]
		}
		if st.Fight.Them != "" {
			line += ", du blir träffad " + hitNames[st.Fight.Them]
		}
		if st.Fight.Weary {
			line += ". Ni är trötta och träffar lättare"
		}
		add(line + ".")
	}
	var others []string
	for _, w := range st.Players {
		if w.ID != st.You && !w.Hidden && w.X == me.X && w.Y == me.Y && w.Status == ormtornet.StatusIn {
			others = append(others, styleTitle.Render(fmt.Sprint(w.Slot+1))+" "+string(w.Name))
		}
	}
	if len(others) > 0 {
		add("Här står också " + strings.Join(others, ", ") + ".")
	}
	for _, r := range st.Rooms {
		if r.X != me.X || r.Y != me.Y {
			continue
		}
		switch {
		case r.Chamber():
			add(styleKey.Render("S tar skatt. ") + string(st.SleepText))
		case r.Chest:
			add(styleKey.Render("S bänder upp kistan.") + " Det behövs två i rummet.")
		case r.Bowl:
			add(styleKey.Render("S tar mynten i skålen."))
		case r.Hide == "tom":
			add(styleKey.Render("S gömmer halva ditt guld under en lös sten."))
		case r.Hide == "ditt":
			add(styleKey.Render("S tar fram ditt gömda guld."))
		}
	}
	if st.Dark > 0 {
		add(styleDim.Render("Du ser inga dörrar i mörkret. Pröva dig fram."))
	}
	if st.Pull != "" {
		add(styleKey.Render("T drar tillbaka") + " en vandrare som gick ut med " + string(st.Pull) + " guld. Du får en del, men också ormens blick.")
	}
}

const serpentArt = `      ____
  ___/ o o\
 /  __  ^ /~<
|  /  \__/   __
 \ \_____ __/  \
  \______V_____/`

// bigCard är ett kort som ska synas stort, som inträdet och uppvaknandet.
// Det står i kartans plats tills man trycker på en tangent.
func bigCard(s ormtornet.Shown, width int) string {
	inner := max(width-4, 10)
	var lines []string
	if s.Wakes && inner >= 17 {
		lines = append(lines, strings.Split(styleError.Render(serpentArt), "\n")...)
		lines = append(lines, "")
	}
	lines = append(lines, strings.Split(wrap(string(s.Card.Text), inner), "\n")...)
	return box(string(s.Card.Title), lines, width)
}
