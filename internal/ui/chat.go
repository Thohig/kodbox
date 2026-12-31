package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/core"
	"kodbox/internal/hub"
	"kodbox/internal/party"
	"kodbox/internal/sanitize"
)

const (
	chatPage     = 100 // rader som hämtas åt gången ur historiken
	chatKeep     = 500 // rader som hålls i minnet när man står längst ner
	readInterval = 10 * time.Second

	// Levande skrivande: det man skriver visas för de andra i kanalen
	// medan man skriver, men skickas högst så här ofta.
	draftInterval = 250 * time.Millisecond
	// Ett utkast som inte har ändrats på så här länge visas inte längre.
	// Det fångar också utkast vars sista uppdatering tappades bort.
	draftLifetime = 30 * time.Second
)

// chat är chatten: en kanal i taget, med historik och nya rader i realtid.
type chat struct {
	online   []hub.Presence // vilka som är inne, nil = läs om
	env      *env
	channels []core.Channel
	current  int
	messages []core.Message
	more     bool          // det finns äldre historik att hämta
	unread   map[int64]int // nya rader i andra kanaler
	input    textinput.Model
	message  string // fel eller besked på statusraden
	good     bool   // message är ett gott besked, inte ett fel

	// Bläddring: hur många rader upp från botten fönstret står.
	offset int

	// Val av rad att ta bort (sysop). selected är ett index i messages.
	selecting bool
	selected  int

	// Läsmärket sparas inte för varje ny rad utan med jämna mellanrum
	// och när man lämnar kanalen, så att en livlig chatt inte ger en
	// databasskrivning per rad och läsare.
	readDirty bool

	// Levande skrivande. drafts är vad andra håller på att skriva, per
	// session. draftSent är det senaste vi själva har visat för de andra,
	// och draftTimer säger att en uppdatering redan är på väg.
	drafts     map[int64]draft
	audience   []int64        // vilka som får se kanalen, nil = alla
	moderator  bool           // får ta bort rader i kanalen
	help       bool           // visar kommandona
	hidden     []core.Channel // projektens kanaler där inget har hänt på ett tag
	wanted     int64          // en dold kanal man har öppnat och som därför visas
	picking    bool           // väljer kanal i listan över alla
	pick       int
	films      map[int64]*film // filmer som spelas, per rad
	filmTimer  bool
	party      *party.View // den gemensamma vandringen i kanalen, nil om ingen
	partyTimer bool
	mapOpen    bool // visar vandringens karta i stället för raderna
	draftSent  string
	draftTimer bool

	// Färdigbrutna rader, så att de inte bryts om vid varje omritning.
	lines      []chatLine
	linesWidth int
	linesDirty bool
}

type chatLine struct {
	text  string
	index int // vilken rad i messages den hör till, -1 för datumrader
}

type chatTick struct{ owner *chat }

// draft är det någon annan håller på att skriva.
type draft struct {
	hub.Drafting
	at time.Time
}

type draftTick struct{ owner *chat }

// newChat öppnar chatten i den första kanalen som har något nytt,
// annars i den första kanalen.
func newChat(e *env) *chat { return openChat(e, 0) }

// openChat öppnar chatten i den givna kanalen om den finns, annars som
// newChat. Bara kanalen man hamnar i räknas som läst.
func openChat(e *env, channelID int64) *chat {
	c := &chat{env: e, unread: map[int64]int{}, drafts: map[int64]draft{}, input: newInput("> ", e.deps.Limits.ChatMaxLength)}
	news, err := e.deps.Core.SinceLast(e.account.ID, 0)
	if err != nil {
		c.message = err.Error()
	}
	for _, n := range news {
		c.unread[n.Channel.ID] = n.Unread
	}
	c.wanted = channelID
	c.loadChannels()
	start, found := 0, false
	for i, ch := range c.channels {
		if c.unread[ch.ID] > 0 && !found {
			start, found = i, true
		}
	}
	for i, ch := range c.channels {
		if ch.ID == channelID {
			start = i
		}
	}
	c.open(start)
	return c
}

// resumeChat öppnar chatten där man stod före en omstart: samma kanal,
// samma halvskrivna rad och lika långt uppbläddrad.
func resumeChat(e *env, pos Position) *chat {
	c := openChat(e, pos.Channel)
	c.input.SetValue(pos.Input)
	c.input.CursorEnd()
	// Hämta så mycket äldre historik som behövs för att nå dit.
	for c.offset = max(pos.Offset, 0); ; {
		c.render()
		if c.offset <= len(c.lines)-c.rows() || !c.more {
			break
		}
		c.loadOlder()
	}
	c.offset = min(c.offset, max(len(c.lines)-c.rows(), 0))
	return c
}

func (c *chat) position() Position {
	return Position{Screen: "chat", Channel: c.channel().ID, Input: c.input.Value(), Offset: c.offset}
}

func (c *chat) init() tea.Cmd { return tea.Batch(c.tick(), c.draftChanged(), c.partyClock()) }

func (c *chat) tick() tea.Cmd {
	return tea.Tick(readInterval, func(time.Time) tea.Msg { return chatTick{c} })
}

// close anropas när man lämnar chatten eller lägger på.
func (c *chat) close() {
	c.flushRead()
	c.shareDraft("")
}

func (c *chat) channel() core.Channel {
	if c.current < len(c.channels) {
		return c.channels[c.current]
	}
	return core.Channel{}
}

// loadChannels hämtar kanallistan och står kvar i samma kanal.
func (c *chat) loadChannels() {
	currentID := c.channel().ID
	channels, err := c.env.deps.Core.Channels(c.env.account.ID)
	if err != nil {
		c.message = err.Error()
		return
	}
	// Tysta projektkanaler döljs, men aldrig en med något oläst eller den
	// man står i eller har bett om att få se.
	c.channels, c.hidden = nil, nil
	for _, ch := range channels {
		if ch.Quiet && c.unread[ch.ID] == 0 && ch.ID != currentID && ch.ID != c.wanted {
			c.hidden = append(c.hidden, ch)
			continue
		}
		c.channels = append(c.channels, ch)
	}
	for i, ch := range c.channels {
		if ch.ID == currentID {
			c.current = i
		}
	}
}

// open byter kanal och hämtar dess senaste rader.
func (c *chat) open(index int) {
	if len(c.channels) == 0 {
		return
	}
	c.flushRead()
	c.shareDraft("") // utkastet hör till kanalen man lämnar
	c.current = (index + len(c.channels)) % len(c.channels)
	c.offset, c.selecting, c.message = 0, false, ""
	messages, err := c.env.deps.Core.History(c.env.account.ID, c.channel().ID, 0, chatPage)
	if err != nil {
		c.message = err.Error()
	}
	c.messages = messages
	c.more = len(messages) == chatPage
	c.loadAccess()
	c.loadParty()
	c.linesDirty = true
	c.markRead()
}

// loadAccess tar reda på vilka som får se kanalen och om man själv får
// ta bort rader i den. Går det inte att få svar får ingen se utkasten.
func (c *chat) loadAccess() {
	core := c.env.deps.Core
	audience, err := core.ChannelAudience(c.env.account.ID, c.channel().ID)
	if err != nil {
		audience = []int64{}
	}
	c.audience = audience
	c.moderator = core.CanModerate(c.env.account.ID, c.channel().ID)
}

// channelsChanged läser om kanallistan. Har kanalen man står i
// försvunnit, till exempel för att man inte längre är med i projektet,
// hamnar man i den första kanalen.
func (c *chat) channelsChanged() {
	before := c.channel().ID
	c.loadChannels()
	if c.channel().ID != before {
		c.current = 0
		c.open(0)
		return
	}
	c.loadAccess()
}

// loadOlder hämtar en sida äldre historik och lägger den först.
func (c *chat) loadOlder() {
	if !c.more || len(c.messages) == 0 {
		return
	}
	older, err := c.env.deps.Core.History(c.env.account.ID, c.channel().ID, c.messages[0].ID, chatPage)
	if err != nil {
		c.message = err.Error()
		return
	}
	c.more = len(older) == chatPage
	c.messages = append(older, c.messages...)
	c.selected += len(older)
	c.linesDirty = true
}

// markRead noterar att allt i kanalen är sett. Det sparas av flushRead.
func (c *chat) markRead() {
	delete(c.unread, c.channel().ID)
	c.readDirty = len(c.messages) > 0
}

func (c *chat) flushRead() {
	if !c.readDirty || len(c.messages) == 0 {
		return
	}
	c.readDirty = false
	last := c.messages[len(c.messages)-1].ID
	c.env.deps.Core.MarkRead(c.env.account.ID, c.channel().ID, last)
}

func (c *chat) title() string { return "Chatt #" + c.channel().Name }

func (c *chat) hints() string {
	if c.picking {
		return hintLine(hint("↑↓", "välj kanal"), hint("Enter", "öppna"), hint("Esc", "avbryt"))
	}
	if c.selecting {
		return hintLine(hint("↑↓", "välj rad"), hint("Enter", "ta bort"), hint("Esc", "avbryt"))
	}
	hints := []string{hint("Esc", "meny"), hint("Tab", "kanal")}
	if c.env.narrow() {
		return hintLine(append(hints, hint("↑↓", "bläddra"))...)
	}
	hints = append(hints, hint("PgUp/PgDn", "bläddra"), styleKey.Render("/hjälp"))
	if c.env.account.HideTyping {
		hints = append(hints, hint("Ctrl+T", "visa skrivande"))
	} else {
		hints = append(hints, hint("Ctrl+T", "dölj skrivande"))
	}
	if c.moderator {
		hints = append(hints, hint("/radera", "rad"))
	}
	return hintLine(hints...)
}

// rows är höjden på meddelandefönstret: allt utom kanalraden, raden
// med vilka som är inne, utkasten, statusraden och inmatningsraden.
func (c *chat) rows() int {
	fixed := 4 // kanalraden, vilka som är inne, status och inmatning
	if c.listed() {
		fixed = 3
	}
	return max(c.env.bodyHeight()-fixed-len(c.draftLines())-len(c.partyLines())-len(c.commandLines()), 1)
}

// replace byter ut en rad som har ändrats eller tagits bort.
func (c *chat) replace(m core.Message) {
	for i := range c.messages {
		if c.messages[i].ID == m.ID {
			c.messages[i], c.linesDirty = m, true
		}
	}
}

func (c *chat) update(msg tea.Msg) (screen, tea.Cmd) {
	next, cmd := c.handle(msg)
	return next, tea.Batch(cmd, c.partyClock())
}

func (c *chat) handle(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case hub.Posted:
		c.posted(msg.Message)
		return c, c.playFilm(msg.Message)
	case hub.PartyChanged:
		if msg.ChannelID == c.channel().ID {
			c.loadParty()
		}
		return c, nil
	case partyTick:
		if msg.owner == c {
			c.partyTimer = false
			c.loadParty()
		}
		return c, nil
	case partyStarted:
		if msg.owner != c {
			return c, nil
		}
		c.loadParty()
		if c.message == partyOpens {
			c.message, c.good = "", false
		}
		var cmd tea.Cmd
		if msg.err != nil {
			c.message, cmd = fail(msg.err)
			c.good = false
		}
		return c, cmd
	case filmTick:
		if msg.owner != c {
			return c, nil
		}
		return c, c.nextFrames()
	case hub.Deleted:
		c.replace(msg.Message)
		return c, nil
	case evalDone:
		if msg.owner != c {
			return c, nil
		}
		return c, c.pythonDone(msg)
	case hub.Changed:
		c.replace(msg.Message)
		return c, nil
	case hub.ChannelsChanged, hub.AccountChanged:
		c.channelsChanged()
		return c, nil
	case hub.Drafting:
		if msg.Text == "" {
			delete(c.drafts, msg.Session)
		} else {
			c.drafts[msg.Session] = draft{msg, time.Now()}
		}
		return c, nil
	case hub.PresenceChanged:
		c.online = nil // läses om när raden ritas
		c.dropDraftsFromThoseWhoLeft()
		return c, nil
	case draftTick:
		if msg.owner == c {
			c.draftTimer = false
			c.shareDraft(c.input.Value())
		}
		return c, nil
	case chatTick:
		if msg.owner != c {
			return c, nil // en klocka från ett tidigare besök i chatten
		}
		c.flushRead()
		return c, c.tick()
	case tea.KeyPressMsg:
		if c.good {
			c.message, c.good = "", false
		}
		if c.mapOpen {
			c.mapOpen = false
			return c, nil
		}
		if c.help {
			c.help = false // tangenten stänger bara listan
			return c, nil
		}
		if c.picking {
			c.updatePicking(msg)
			return c, nil
		}
		if c.selecting {
			return c.updateSelecting(msg)
		}
		switch msg.String() {
		case "esc":
			return c, goTo(newMenu)
		case "tab":
			c.open(c.current + 1)
			return c, c.draftChanged()
		case "shift+tab":
			c.open(c.current - 1)
			return c, c.draftChanged()
		case "ctrl+t":
			return c.toggleTyping()
		case "pgup":
			c.scroll(c.rows() - 1)
			return c, nil
		case "pgdown":
			c.scroll(-(c.rows() - 1))
			return c, nil
		case "up":
			c.scroll(1)
			return c, nil
		case "down":
			c.scroll(-1)
			return c, nil
		case "enter":
			return c.send()
		}
	}
	var cmd tea.Cmd
	c.input, cmd = c.input.Update(msg)
	return c, tea.Batch(cmd, c.draftChanged())
}

// draftChanged ser till att de andra snart får se det som står på
// inmatningsraden. Flera ändringar tätt inpå blir en enda uppdatering.
func (c *chat) draftChanged() tea.Cmd {
	if c.draftTimer || c.shownDraft(c.input.Value()) == c.draftSent {
		return nil
	}
	c.draftTimer = true
	return tea.Tick(draftInterval, func(time.Time) tea.Msg { return draftTick{c} })
}

// shownDraft är det andra får se av texten på inmatningsraden: ingenting
// om man har valt att dölja sitt skrivande, och aldrig kommandon.
func (c *chat) shownDraft(text string) string {
	text = strings.TrimSpace(text)
	if c.env.account.HideTyping || strings.HasPrefix(text, "/") {
		return ""
	}
	return text
}

// shareDraft visar texten för de andra i kanalen, om något har ändrats.
func (c *chat) shareDraft(text string) {
	text = c.shownDraft(text)
	if text == c.draftSent || c.env.client == nil {
		return
	}
	c.draftSent = text
	c.env.deps.Hub.Draft(c.env.client, c.channel().ID, text, c.audience)
}

// toggleTyping väljer om andra ska få se vad man skriver medan man
// skriver. Valet sparas på kontot.
func (c *chat) toggleTyping() (screen, tea.Cmd) {
	account, err := c.env.deps.Core.SetHideTyping(c.env.account.ID, !c.env.account.HideTyping)
	if err != nil {
		var cmd tea.Cmd
		c.message, cmd = fail(err)
		return c, cmd
	}
	c.env.account = account
	if account.HideTyping {
		c.shareDraft("")
		c.message, c.good = "Ditt skrivande är dolt för andra.", true
		return c, nil
	}
	c.message, c.good = "Andra ser nu medan du skriver.", true
	return c, c.draftChanged()
}

// dropDraftsFromThoseWhoLeft tar bort utkast från konton som inte
// längre är inne.
func (c *chat) dropDraftsFromThoseWhoLeft() {
	if len(c.drafts) == 0 {
		return
	}
	online := map[int64]bool{}
	for _, p := range c.env.deps.Hub.Online() {
		online[p.AccountID] = true
	}
	for session, d := range c.drafts {
		if !online[d.AccountID] {
			delete(c.drafts, session)
		}
	}
}

// draftLines är raderna som visar vad andra skriver i den här kanalen
// just nu, en rad per person. De tar aldrig mer än en liten del av
// skärmen: är det många som skriver slås resten ihop till en rad.
func (c *chat) draftLines() []string {
	if c.selecting {
		return nil
	}
	var current []draft
	for _, d := range c.drafts {
		if d.ChannelID == c.channel().ID && time.Since(d.at) < draftLifetime {
			current = append(current, d)
		}
	}
	if len(current) == 0 {
		return nil
	}
	sort.Slice(current, func(i, j int) bool {
		if current[i].Name != current[j].Name {
			return current[i].Name < current[j].Name
		}
		return current[i].Session < current[j].Session
	})
	room := 3
	if c.env.bodyHeight() < 16 {
		room = 2
	}
	var lines []string
	for i, d := range current {
		if i == room-1 && len(current) > room {
			lines = append(lines, styleDim.Render(fmt.Sprintf("… och %d till skriver", len(current)-i)))
			break
		}
		lines = append(lines, c.draftLine(d))
	}
	return lines
}

// draftLine visar ett utkast på en rad. Får det inte plats visas slutet,
// eftersom det är där det händer.
func (c *chat) draftLine(d draft) string {
	const cursor = "▌"
	label := d.Name + " skriver: "
	text := d.Text
	if room := c.width() - lipgloss.Width(label) - lipgloss.Width(cursor); lipgloss.Width(text) > room {
		r := []rune(text)
		for len(r) > 0 && lipgloss.Width(string(r))+1 > room {
			r = r[1:]
		}
		text = "…" + string(r)
	}
	return nameColor(d.Name).Render(d.Name) + styleDim.Render(" skriver: "+text+cursor)
}

// posted tar emot en ny rad från hubben, även ens egna.
func (c *chat) posted(m core.Message) {
	if m.ChannelID != c.channel().ID {
		// En dold kanal kommer tillbaka när något händer i den.
		if slices.ContainsFunc(c.hidden, func(ch core.Channel) bool { return ch.ID == m.ChannelID }) {
			defer c.loadChannels()
		}
		if !m.By(c.env.account.ID) {
			c.unread[m.ChannelID]++
		}
		return
	}
	c.messages = append(c.messages, m)
	c.linesDirty = true
	if c.offset > 0 {
		// Står man uppbläddrad ska texten inte hoppa när det kommer nytt.
		c.offset += len(c.messageLines(m, c.width(), false))
	}
	if c.offset == 0 && !c.selecting {
		if extra := len(c.messages) - chatKeep; extra > 0 {
			c.messages = c.messages[extra:]
			c.more = true
		}
		c.markRead()
	}
}

// scroll flyttar fönstret uppåt (positivt) eller nedåt, och hämtar
// äldre historik när man närmar sig toppen.
func (c *chat) scroll(delta int) {
	c.offset += delta
	c.render()
	if c.offset > len(c.lines)-c.rows() && c.more {
		c.loadOlder()
		c.render()
	}
	c.offset = min(max(c.offset, 0), max(len(c.lines)-c.rows(), 0))
	if c.offset == 0 {
		c.markRead()
	}
}

func (c *chat) send() (screen, tea.Cmd) {
	text := strings.TrimSpace(c.input.Value())
	if text == "" {
		return c, nil
	}
	switch text {
	case "/radera":
		c.input.Reset()
		return c.startSelecting()
	case "/skriv": // samma som Ctrl+T, för terminaler utan Ctrl
		c.input.Reset()
		return c.toggleTyping()
	case "/kanaler":
		c.input.Reset()
		c.picking, c.pick, c.message = true, c.current, ""
		return c, nil
	case "/torn", "/torn sluta":
		var cmd tea.Cmd
		var err error
		if text == "/torn" {
			cmd, err = c.startParty()
		} else {
			err = c.stopParty()
		}
		if err != nil {
			c.message, cmd = fail(err)
			c.good = false
			return c, cmd
		}
		c.input.Reset()
		c.message, c.offset = "", 0
		if cmd != nil {
			c.message, c.good = partyOpens, true
		}
		return c, cmd
	case "/karta":
		if c.party == nil || !c.party.Got {
			c.message = "Det finns ingen karta. " + capitalizeFirst(party.ErrNone.Error()) + "."
			return c, nil
		}
		c.input.Reset()
		c.mapOpen, c.message = true, ""
		return c, nil
	case "/hjälp", "/hjalp", "/?":
		c.input.Reset()
		c.help, c.message = true, ""
		return c, nil
	}
	if command, reason, _ := strings.Cut(text, " "); command == "/borta" {
		c.input.Reset()
		c.shareDraft("")
		if r := []rune(sanitize.Line(reason)); len(r) > awayReasonMax {
			reason = string(r[:awayReasonMax])
		} else {
			reason = string(r)
		}
		c.env.deps.Hub.SetAway(c.env.client, reason)
		c.message, c.good = "Borta. En tangent tar dig tillbaka.", true
		return c, nil
	}
	if command, code, _ := strings.Cut(text, " "); strings.EqualFold(command, "/python") || strings.EqualFold(command, "/film") {
		cmd, err := c.python(strings.ToLower(command), code)
		if err != nil {
			c.message, cmd = fail(err)
			return c, cmd
		}
		c.input.Reset()
		c.shareDraft("")
		c.message, c.good, c.offset = pythonRuns, true, 0
		return c, cmd
	}
	if err := c.post(text); err != nil {
		// Texten står kvar så att man kan försöka igen.
		var cmd tea.Cmd
		c.message, cmd = fail(err)
		return c, cmd
	}
	// Raden visas när den kommer tillbaka från hubben, som för alla andra.
	c.input.Reset()
	c.shareDraft("")
	c.message, c.offset = "", 0
	return c, nil
}

// startSelecting låter den som får ta bort rader peka ut en. Kontrollen
// här är bara en genväg; det är core som avgör om borttagningen får göras.
func (c *chat) startSelecting() (screen, tea.Cmd) {
	if !c.moderator {
		c.message = core.ErrForbidden.Error()
		return c, nil
	}
	if len(c.messages) == 0 {
		return c, nil
	}
	c.selecting, c.selected, c.message = true, len(c.messages)-1, ""
	c.linesDirty = true
	return c, nil
}

func (c *chat) updateSelecting(key tea.KeyPressMsg) (screen, tea.Cmd) {
	c.linesDirty = true
	switch key.String() {
	case "esc":
		c.selecting, c.offset = false, 0
	case "up":
		if c.selected == 0 {
			c.loadOlder()
		}
		c.selected = max(c.selected-1, 0)
	case "down":
		c.selected = min(c.selected+1, len(c.messages)-1)
	case "enter":
		c.selecting, c.offset = false, 0
		if err := c.env.deps.Core.DeleteMessage(c.env.account.ID, c.messages[c.selected].ID); err != nil {
			var cmd tea.Cmd
			c.message, cmd = fail(err)
			return c, cmd
		}
		c.message, c.good = "Raden är borttagen.", true
	}
	return c, nil
}

// render bryter om raderna när något har ändrats eller bredden är ny.
func (c *chat) render() {
	width := c.width()
	if !c.linesDirty && width == c.linesWidth {
		return
	}
	c.lines = c.lines[:0]
	var lastDay string
	for i, m := range c.messages {
		if day := dayOf(m.At); day != lastDay {
			lastDay = day
			c.lines = append(c.lines, chatLine{styleDim.Render("── " + day + " ──"), -1})
		}
		for _, text := range c.messageLines(m, width, c.selecting && i == c.selected) {
			c.lines = append(c.lines, chatLine{text, i})
		}
	}
	c.linesWidth, c.linesDirty = width, false
}

// messageLines ger en chattrad som en eller flera skärmrader:
// "15:04 Namn: text", med fortsättningsrader indragna under namnet.
func (c *chat) messageLines(m core.Message, width int, selected bool) []string {
	const indent = 6 // "15:04 "
	body := m.Body
	if m.Deleted {
		body = "[borttagen av sysop]"
	}
	tag, sep := messageLead(m)
	name := messageName(m)
	lead := tag + name + strings.TrimRight(sep, " ")
	wrapped := strings.Split(lipgloss.Wrap(tag+name+sep+body, max(width-indent, 10), ""), "\n")

	nameStyle := nameColor(m.Author)
	if m.AccountID == c.env.account.ID {
		nameStyle = styleAccent
	}
	lines := make([]string, len(wrapped))
	for i, text := range wrapped {
		text = strings.TrimRight(text, " ")
		prefix := strings.Repeat(" ", indent)
		switch {
		case selected:
			if i == 0 {
				prefix = m.At.Format("15:04") + " "
			}
			lines[i] = lipgloss.NewStyle().Reverse(true).Render(prefix + text)
			continue
		case i == 0:
			prefix = styleDim.Render(m.At.Format("15:04")) + " "
			rest, whole := strings.CutPrefix(text, lead)
			if !whole {
				break // så smalt att inte ens namnet ryms på raden
			}
			if m.Deleted {
				rest = styleDim.Render(rest)
			}
			text = styleDim.Render(tag) + nameStyle.Render(name) + styleDim.Render(strings.TrimRight(sep, " ")) + rest
		case m.Deleted:
			text = styleDim.Render(text)
		}
		lines[i] = prefix + text
	}
	// Rader under chattraden, till exempel en körnings utskrift.
	if m.Detail != "" {
		for _, text := range strings.Split(strings.ReplaceAll(m.Detail, "\t", "    "), "\n") {
			text = strings.Repeat(" ", indent) + ansi.Truncate(text, max(width-indent, 10), "…")
			if selected {
				lines = append(lines, lipgloss.NewStyle().Reverse(true).Render(text))
			} else {
				lines = append(lines, styleDim.Render(text))
			}
		}
	}
	return lines
}

func dayOf(t time.Time) string {
	now := time.Now()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return "i dag"
	}
	day := fmt.Sprintf("%d %s", t.Day(), months[t.Month()-1])
	if t.Year() != now.Year() {
		day += fmt.Sprintf(" %d", t.Year())
	}
	return day
}

var nameColors = []string{"10", "11", "12", "14", "9", "6", "3", "2"}

// nameColor ger varje namn en egen färg, alltid samma.
func nameColor(name string) lipgloss.Style {
	sum := 0
	for _, r := range name {
		sum += int(r)
	}
	return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(nameColors[sum%len(nameColors)]))
}

func (c *chat) view() string {
	e := c.env
	c.render()
	drafts := c.draftLines()
	rows := c.rows()

	// Håll den valda raden inom fönstret.
	if c.selecting {
		first, last := -1, -1
		for i, line := range c.lines {
			if line.index == c.selected {
				if first < 0 {
					first = i
				}
				last = i
			}
		}
		bottom := len(c.lines) - c.offset // första raden under fönstret
		if last >= bottom {
			c.offset = len(c.lines) - last - 1
		} else if first < bottom-rows {
			c.offset = len(c.lines) - first - rows
		}
	}
	c.offset = min(max(c.offset, 0), max(len(c.lines)-rows, 0))

	end := len(c.lines) - c.offset
	start := max(end-rows, 0)
	window := make([]string, 0, rows)
	for i := start; i < end; i++ {
		window = append(window, c.lines[i].text)
	}
	// Få rader hamnar längst ner, närmast inmatningsraden.
	for len(window) < rows {
		window = append([]string{""}, window...)
	}
	if len(c.messages) == 0 && c.message == "" {
		window[rows-1] = styleDim.Render("Här är det tomt. Skriv något!")
	}

	if c.mapOpen && c.party != nil {
		window = c.partyMap(rows)
	} else if !c.help && !c.picking {
		c.addScrollbar(window, start)
	}
	if c.help {
		window = helpLines(rows, c.width())
	}
	if c.picking {
		window = c.channelLines(rows)
	}

	status := ""
	switch {
	case c.help, c.mapOpen:
		status = styleDim.Render("Tryck en tangent för att fortsätta.")
	case c.message != "" && c.good:
		status = styleGood.Render(c.message)
	case c.message != "":
		status = styleError.Render(c.message)
	case c.selecting:
		status = styleKey.Render("Välj raden som ska tas bort och tryck Enter.")
	case c.offset > 0:
		status = styleDim.Render("↑ äldre rader · PgDn för de senaste")
	}

	c.input.SetWidth(max(e.width-4, 5))
	input := c.input.View()
	if c.selecting || c.picking {
		input = ""
	}
	window = append(append(append(c.partyLines(), window...), drafts...), c.commandLines()...)
	body := c.onlineLine() + "\n" + strings.Join(window, "\n")
	if c.listed() {
		body = lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(c.pane()).Render(strings.Join(window, "\n")),
			strings.Join(c.onlineList(len(window)), "\n"))
	}
	return c.tabs() + "\n" + body + "\n" + status + "\n" + input
}

// awayReasonMax är längsta orsaken man kan ge med /borta.
const awayReasonMax = 30

// welcomeBack hälsar den som varit borta välkommen tillbaka.
func (c *chat) welcomeBack(missed int) {
	c.good = true
	switch missed {
	case 0:
		c.message = "Välkommen tillbaka."
	case 1:
		c.message = "Välkommen tillbaka. 1 ny rad medan du var borta."
	default:
		c.message = fmt.Sprintf("Välkommen tillbaka. %d nya rader medan du var borta.", missed)
	}
}

// onlineLine är raden med vilka som är inne på Kodbox just nu, den som
// varit inne längst först. De som inte ryms räknas i slutet.
func (c *chat) onlineLine() string {
	if c.online == nil {
		c.online = c.env.deps.Hub.Online()
	}
	line, used := styleDim.Render("Inne: "), 6
	for i, p := range c.online {
		name, sep := p.Name, ""
		if i > 0 {
			sep = ", "
		}
		if p.Away {
			name += " (borta)"
		}
		rest := fmt.Sprintf(" +%d", len(c.online)-i)
		// Namnet ska rymmas, och efter det också räknaren om fler återstår.
		need := used + len([]rune(sep+name))
		if i < len(c.online)-1 {
			need += len([]rune(rest)) - 1
		}
		if need > c.env.width && i > 0 {
			return line + styleDim.Render(rest)
		}
		style := styleBold
		switch {
		case p.Away:
			style = styleDim
		case p.AccountID == c.env.account.ID:
			style = styleAccent
		}
		line += styleDim.Render(sep) + style.Render(name)
		used += len([]rune(sep + name))
	}
	return line
}

// onlineWidth är bredden på listan över vilka som är inne, med strecket.
const onlineWidth = 22

// listed säger om listan får plats till höger om raderna. Annars står
// namnen på en rad överst.
func (c *chat) listed() bool { return c.env.width >= 80 }

// width är bredden som chattraderna får. Kolumnen efter dem är
// rullningslistens, även när den inte syns, så att texten inte bryts om.
// En smal terminal har ingen list, eftersom texten behöver bredden.
func (c *chat) width() int {
	if c.env.narrow() {
		return c.pane()
	}
	return c.pane() - 1
}

// pane är bredden på chattraderna och rullningslisten.
func (c *chat) pane() int {
	if c.listed() {
		return c.env.width - onlineWidth - 1
	}
	return c.env.width
}

// addScrollbar ritar en list till höger om raderna som visar var i
// historiken man är. Den syns bara när det finns något att bläddra till.
// Finns det äldre rader som inte är hämtade når den inte ända upp.
func (c *chat) addScrollbar(window []string, start int) {
	rows, total := len(window), len(c.lines)
	if total <= rows || rows < 3 || c.env.narrow() {
		return
	}
	size := max(rows*rows/total, 1)
	top := start * (rows - size) / (total - rows)
	if c.more {
		top = min(max(top, 1), rows-size)
	}
	for i := range window {
		mark := styleDim.Render("░")
		if i >= top && i < top+size {
			mark = styleAccent.Render("█")
		}
		window[i] += strings.Repeat(" ", max(c.width()-lipgloss.Width(window[i]), 0)) + mark
	}
}

// onlineList är listan över vilka som är inne, exakt rows rader hög. De
// som är borta står sist, med orsaken under namnet om de har sagt någon.
func (c *chat) onlineList(rows int) []string {
	if c.online == nil {
		c.online = c.env.deps.Hub.Online()
	}
	const inner = onlineWidth - 2
	var people [][]string // en eller två rader per person
	var away [][]string
	for _, p := range c.online {
		if p.Away {
			lines := []string{styleDim.Render(ansi.Truncate(p.Name, inner-6, "…") + " borta")}
			if p.Reason != "" {
				lines = append(lines, styleDim.Render(ansi.Truncate("  "+p.Reason, inner, "…")))
			}
			away = append(away, lines)
			continue
		}
		style := nameColor(p.Name)
		if p.AccountID == c.env.account.ID {
			style = styleAccent
		}
		people = append(people, []string{style.Render(ansi.Truncate(p.Name, inner, "…"))})
	}
	people = append(people, away...)
	out := []string{styleTitle.Render(fmt.Sprintf("Inne (%d)", len(c.online)))}
	for i, lines := range people {
		room := rows - len(out)
		if i < len(people)-1 {
			room-- // plats för räknaren
		}
		if room < 1 {
			out = append(out, styleDim.Render(fmt.Sprintf("+%d till", len(people)-i)))
			break
		}
		out = append(out, lines[:min(len(lines), room)]...)
	}
	for len(out) < rows {
		out = append(out, "")
	}
	out = out[:rows]
	for i := range out {
		out[i] = styleDim.Render("│ ") + out[i]
	}
	return out
}

// tabs är kanalraden.
func (c *chat) tabs() string {
	label := func(ch core.Channel) string {
		name := "#" + ch.Name
		switch {
		case ch.ID == c.channel().ID:
			return styleTitle.Reverse(true).Render(" " + name + " ")
		case c.unread[ch.ID] > 0:
			return styleGood.Render(fmt.Sprintf("%s (%d)", name, c.unread[ch.ID]))
		}
		return styleDim.Render(name)
	}
	var tabs []string
	for _, ch := range c.channels {
		tabs = append(tabs, label(ch))
	}
	if lipgloss.Width(strings.Join(tabs, "  ")) > c.env.width {
		// Alla får inte plats: börja med den aktuella så att den syns.
		tabs = tabs[:0]
		for i := range c.channels {
			tabs = append(tabs, label(c.channels[(c.current+i)%len(c.channels)]))
		}
	}
	line := strings.Join(tabs, "  ")
	if topic := c.channel().Topic; topic != "" && lipgloss.Width(line)+lipgloss.Width(topic)+3 <= c.env.width {
		line += styleDim.Render(" · " + topic)
	}
	return line
}
