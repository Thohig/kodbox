// Package hub håller reda på vilka som är inne just nu och sprider
// händelser (nya chattrader, närvaro) till deras sessioner.
//
// Hubben väntar aldrig på en session. Varje session har en egen kö med
// plats för ett antal händelser; är kön full har klienten inte hunnit med
// och kopplas ner, i stället för att bromsa alla andra.
package hub

import (
	"errors"
	"slices"
	"sort"
	"sync"
	"time"

	"kodbox/internal/core"
	"kodbox/internal/sanitize"
)

// Händelser som skickas till sessionerna.
type (
	Posted          struct{ core.Message }
	Deleted         struct{ core.Message }
	Changed         struct{ core.Message } // en omröstning har fått en röst eller avslutats
	PresenceChanged struct{}
	Arrived         struct { // någon har ringt upp, och var inte redan inne
		AccountID int64
		Name      string
	}
	ChannelsChanged struct{}                  // kanaler, projekt eller medlemskap har ändrats
	AccountChanged  struct{}                  // det egna kontots funktioner har ändrats
	BoardChanged    struct{}                  // något på anslagstavlan har ändrats
	PartyChanged    struct{ ChannelID int64 } // något i kanalens gemensamma vandring har ändrats
	ProjectActivity struct{ core.ProjectEvent }

	// Drafting är det någon håller på att skriva i en kanal, innan raden
	// är skickad. Tom Text betyder att utkastet är borta. Utkast sparas
	// aldrig någonstans.
	Drafting struct {
		Session   int64 // vilken session som skriver
		AccountID int64
		Name      string
		ChannelID int64
		Text      string
	}
)

// DocChanged säger till en session att dokumentet den redigerar har
// ändrats av någon annan. Själva ändringen finns i dokumentet.
type DocChanged struct{}

// Nudge lägger en påminnelse i sessionens kö utan att vänta. Som utkast
// i chatten får den tappas bort: en session som ligger efter får ingen,
// och ritar om nästa gång något annat händer.
func (h *Hub) Nudge(c *Client, event any) { h.nudgeLocked(c, event) }

func (*Hub) nudgeLocked(c *Client, event any) {
	if c == nil || len(c.Events) > queueSize-draftRoom {
		return
	}
	select {
	case c.Events <- event:
	default:
	}
}

var (
	ErrFull            = errors.New("alla linjer är upptagna, försök igen om en stund")
	ErrTooManySessions = errors.New("du är redan inne från för många enheter")
)

// queueSize är hur många händelser en session får ligga efter.
const queueSize = 256

// Utkast är inte viktiga nog att koppla ner någon för. De skickas bara
// till sessioner som har gott om plats i kön, och klipps vid en längd
// som rymmer den längsta chattrad någon kan tänkas tillåta.
const (
	draftRoom      = queueSize / 2
	draftMaxLength = 2000
)

// Client är en inloggad session.
type Client struct {
	ID          int64 // unikt för sessionen så länge programmet kör
	AccountID   int64
	Name        string
	Fingerprint string
	Since       time.Time

	// Events ska läsas av sessionen tills Done stängs.
	Events chan any

	done   chan struct{}
	once   sync.Once
	reason string

	// Det här skyddas av hubbens lås.
	active     time.Time // senaste tangenttryckningen
	idle       bool      // har varit stilla så länge att sessionen räknas som borta
	away       bool      // har själv sagt sig vara borta
	awaySince  time.Time
	awayReason string
	doing      string // vad sessionen gör, så som det visas för andra
}

// Done stängs när sessionen ska brytas. Reason säger varför.
func (c *Client) Done() <-chan struct{} { return c.done }

// Reason är giltig först när Done är stängd.
func (c *Client) Reason() string { return c.reason }

func (c *Client) kick(reason string) {
	c.once.Do(func() {
		c.reason = reason
		close(c.done)
	})
}

type Hub struct {
	mu            sync.Mutex
	clients       map[*Client]struct{}
	lastID        int64
	maxTotal      int
	maxPerAccount int
	awayAfter     time.Duration // 0 = ingen blir borta av sig själv
	watch         sync.Once

	quietUntil time.Time           // fram till dess berättas inte att någon ringer upp
	left       map[int64]time.Time // när konton som inte är inne lade på
}

func New(maxTotal, maxPerAccount int) *Hub {
	return &Hub{clients: map[*Client]struct{}{}, left: map[int64]time.Time{}, maxTotal: maxTotal, maxPerAccount: maxPerAccount}
}

// returnTime är hur länge den som lägger på kan ringa upp igen utan att
// det räknas som att någon kommer. En linje som glappar ska inte plinga.
const returnTime = time.Minute

// Quiet gör att det inte berättas att någon ringer upp på ett tag. Efter
// en omstart kommer alla linjer tillbaka på en gång, och ingen av dem är
// någon som just har kommit.
func (h *Hub) Quiet(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.quietUntil = time.Now().Add(d)
}

// arrivedLocked berättar för de andra att kontot har ringt upp.
func (h *Hub) arrivedLocked(a core.Account) {
	now := time.Now()
	for id, at := range h.left {
		if now.Sub(at) >= returnTime {
			delete(h.left, id)
		}
	}
	if _, back := h.left[a.ID]; back || now.Before(h.quietUntil) {
		return
	}
	for c := range h.clients {
		if c.AccountID != a.ID {
			h.nudgeLocked(c, Arrived{a.ID, a.Name})
		}
	}
}

// Join registrerar en ny session för kontot, om gränserna tillåter det.
// Varje lyckat Join ska följas av ett Leave.
func (h *Hub) Join(a core.Account, fingerprint string) (*Client, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients) >= h.maxTotal {
		return nil, ErrFull
	}
	sessions := 0
	for c := range h.clients {
		if c.AccountID == a.ID {
			sessions++
		}
	}
	if sessions >= h.maxPerAccount {
		return nil, ErrTooManySessions
	}
	h.lastID++
	c := &Client{
		ID:          h.lastID,
		AccountID:   a.ID,
		Name:        a.Name,
		Fingerprint: fingerprint,
		Since:       time.Now(),
		active:      time.Now(),
		Events:      make(chan any, queueSize),
		done:        make(chan struct{}),
	}
	h.clients[c] = struct{}{}
	h.broadcastLocked(PresenceChanged{})
	if sessions == 0 {
		h.arrivedLocked(a)
	}
	return c, nil
}

func (h *Hub) Leave(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.clients[c]; !ok {
		return
	}
	delete(h.clients, c)
	h.left[c.AccountID] = time.Now()
	for other := range h.clients {
		if other.AccountID == c.AccountID {
			delete(h.left, c.AccountID)
		}
	}
	h.broadcastLocked(PresenceChanged{})
}

// Presence är ett konto som är inne, med en eller flera sessioner.
type Presence struct {
	AccountID int64
	Name      string
	Sessions  int
	Since     time.Time // den äldsta sessionen

	// Away gäller när kontots alla sessioner är borta: stilla länge nog,
	// eller borta för att användaren har sagt det.
	Away      bool
	AwaySince time.Time
	Reason    string // den orsak användaren gav, om någon

	// Doing är vad kontot gör: det som sessionen med den senaste
	// tangenttryckningen gör. Tomt för den som är borta.
	Doing string
}

// WatchIdle gör att en session som inte har fått en tangenttryckning på
// så här länge räknas som borta, tills nästa tangent.
func (h *Hub) WatchIdle(after time.Duration) {
	h.mu.Lock()
	h.awayAfter = after
	h.mu.Unlock()
	h.watch.Do(func() { go h.sweep() })
}

func (h *Hub) sweep() {
	for {
		h.mu.Lock()
		after := h.awayAfter
		if after > 0 {
			changed, now := false, time.Now()
			for c := range h.clients {
				if !c.idle && now.Sub(c.active) >= after {
					c.idle, changed = true, true
				}
			}
			if changed {
				h.broadcastLocked(PresenceChanged{})
			}
		}
		h.mu.Unlock()
		time.Sleep(min(max(after/4, 10*time.Millisecond), 5*time.Second))
	}
}

// Touch antecknar att sessionen har fått en tangenttryckning. Svaret
// säger om sessionen var borta, och alltså just kom tillbaka.
func (h *Hub) Touch(c *Client) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	c.active = time.Now()
	if !c.idle && !c.away {
		return false
	}
	c.idle, c.away, c.awayReason = false, false, ""
	if _, ok := h.clients[c]; ok {
		h.broadcastLocked(PresenceChanged{})
	}
	return true
}

// SetAway markerar sessionen som borta tills nästa tangenttryckning.
func (h *Hub) SetAway(c *Client, reason string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c.away, c.awaySince, c.awayReason = true, time.Now(), reason
	if _, ok := h.clients[c]; ok {
		h.broadcastLocked(PresenceChanged{})
	}
}

// SetDoing antecknar vad sessionen gör. De andra får veta det bara när
// det har ändrats.
func (h *Hub) SetDoing(c *Client, doing string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c.doing == doing {
		return
	}
	c.doing = doing
	if _, ok := h.clients[c]; ok {
		h.broadcastLocked(PresenceChanged{})
	}
}

// IsAway säger om sessionen är borta just nu.
func (h *Hub) IsAway(c *Client) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return c.idle || c.away
}

// Online listar vilka som är inne just nu, den som varit inne längst först.
func (h *Hub) Online() []Presence {
	h.mu.Lock()
	byAccount := map[int64]*Presence{}
	latest := map[int64]time.Time{} // senaste tangenten i sessionen som gav Doing
	for c := range h.clients {
		p := byAccount[c.AccountID]
		if p == nil {
			p = &Presence{AccountID: c.AccountID, Name: c.Name, Since: c.Since, Away: true}
			byAccount[c.AccountID] = p
		}
		p.Sessions++
		// Kontot är borta bara om alla dess sessioner är det, och då
		// sedan den sista av dem blev stilla.
		switch {
		case c.away:
			if c.awaySince.After(p.AwaySince) {
				p.AwaySince = c.awaySince
			}
			if p.Reason == "" {
				p.Reason = c.awayReason
			}
		case c.idle:
			if c.active.After(p.AwaySince) {
				p.AwaySince = c.active
			}
		default:
			p.Away = false
			if last, ok := latest[c.AccountID]; !ok || c.active.After(last) {
				latest[c.AccountID], p.Doing = c.active, c.doing
			}
		}
		if c.Since.Before(p.Since) {
			p.Since = c.Since
		}
	}
	h.mu.Unlock()

	list := make([]Presence, 0, len(byAccount))
	for _, p := range byAccount {
		if !p.Away {
			p.AwaySince, p.Reason = time.Time{}, ""
		}
		list = append(list, *p)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].Since.Equal(list[j].Since) {
			return list[i].Since.Before(list[j].Since)
		}
		return list[i].Name < list[j].Name
	})
	return list
}

// Draft visar för de andra vad sessionen håller på att skriva i kanalen.
// Tom text tar bort utkastet. Till skillnad från allt annat hubben
// skickar får utkast tappas bort: en session som ligger efter får inga,
// i stället för att kopplas ner. Mottagarna låter därför utkast åldras
// bort av sig själva.
//
// audience är kontona som får se kanalen, som i core.Notifier: nil
// betyder alla.
func (h *Hub) Draft(from *Client, channelID int64, text string, audience []int64) {
	text = sanitize.Line(text)
	if r := []rune(text); len(r) > draftMaxLength {
		text = string(r[len(r)-draftMaxLength:]) // slutet är det som skrivs nu
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.clients[from]; !ok {
		return // bara den som är inne får synas
	}
	event := Drafting{Session: from.ID, AccountID: from.AccountID, Name: from.Name, ChannelID: channelID, Text: text}
	for c := range h.clients {
		if c == from || len(c.Events) > queueSize-draftRoom || !inAudience(audience, c.AccountID) {
			continue
		}
		select {
		case c.Events <- event:
		default:
		}
	}
}

// Party säger till dem som ser kanalen att den gemensamma vandringen har
// ändrats. Som utkast får det tappas bort: vandringen läses ändå om varje
// sekund där den visas.
func (h *Hub) Party(channelID int64, audience []int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if inAudience(audience, c.AccountID) {
			h.nudgeLocked(c, PartyChanged{channelID})
		}
	}
}

func inAudience(audience []int64, accountID int64) bool {
	return audience == nil || slices.Contains(audience, accountID)
}

// broadcastLocked lägger händelsen i varje sessions kö utan att vänta.
func (h *Hub) broadcastLocked(event any) { h.sendLocked(event, nil) }

// sendLocked är som broadcastLocked men bara till kontona i audience
// (nil = alla).
func (h *Hub) sendLocked(event any, audience []int64) {
	for c := range h.clients {
		if !inAudience(audience, c.AccountID) {
			continue
		}
		select {
		case c.Events <- event:
		default:
			c.kick("Linjen bröts: din anslutning hann inte med.")
		}
	}
}

func (h *Hub) broadcast(event any) { h.send(event, nil) }

func (h *Hub) send(event any, audience []int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sendLocked(event, audience)
}

// kickWhere bryter alla sessioner som matchar.
func (h *Hub) kickWhere(match func(*Client) bool, reason string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if match(c) {
			c.kick(reason)
		}
	}
}

// Metoderna nedan gör hubben till en core.Notifier.

func (h *Hub) MessagePosted(m core.Message, audience []int64)  { h.send(Posted{m}, audience) }
func (h *Hub) MessageChanged(m core.Message, audience []int64) { h.send(Changed{m}, audience) }
func (h *Hub) MessageDeleted(m core.Message, audience []int64) { h.send(Deleted{m}, audience) }
func (h *Hub) ProjectEvent(e core.ProjectEvent, audience []int64) {
	h.send(ProjectActivity{e}, audience)
}
func (h *Hub) BoardChanged()                  { h.broadcast(BoardChanged{}) }
func (h *Hub) ChannelsChanged()               { h.broadcast(ChannelsChanged{}) }
func (h *Hub) AccountChanged(accountID int64) { h.send(AccountChanged{}, []int64{accountID}) }

func (h *Hub) AccountDisabled(accountID int64) {
	h.kickWhere(func(c *Client) bool { return c.AccountID == accountID },
		"Linjen bröts: kontot är avstängt.")
}

func (h *Hub) KeyRemoved(fingerprint string) {
	h.kickWhere(func(c *Client) bool { return c.Fingerprint == fingerprint },
		"Linjen bröts: nyckeln är borttagen från kontot.")
}
