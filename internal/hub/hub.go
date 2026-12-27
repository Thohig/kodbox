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
	PresenceChanged struct{}
	ChannelsChanged struct{} // kanaler, projekt eller medlemskap har ändrats
	AccountChanged  struct{} // det egna kontots funktioner har ändrats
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
func (h *Hub) Nudge(c *Client, event any) {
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
}

func New(maxTotal, maxPerAccount int) *Hub {
	return &Hub{clients: map[*Client]struct{}{}, maxTotal: maxTotal, maxPerAccount: maxPerAccount}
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
		Events:      make(chan any, queueSize),
		done:        make(chan struct{}),
	}
	h.clients[c] = struct{}{}
	h.broadcastLocked(PresenceChanged{})
	return c, nil
}

func (h *Hub) Leave(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.clients[c]; !ok {
		return
	}
	delete(h.clients, c)
	h.broadcastLocked(PresenceChanged{})
}

// Presence är ett konto som är inne, med en eller flera sessioner.
type Presence struct {
	AccountID int64
	Name      string
	Sessions  int
	Since     time.Time // den äldsta sessionen
}

// Online listar vilka som är inne just nu, den som varit inne längst först.
func (h *Hub) Online() []Presence {
	h.mu.Lock()
	byAccount := map[int64]*Presence{}
	for c := range h.clients {
		p := byAccount[c.AccountID]
		if p == nil {
			p = &Presence{AccountID: c.AccountID, Name: c.Name, Since: c.Since}
			byAccount[c.AccountID] = p
		}
		p.Sessions++
		if c.Since.Before(p.Since) {
			p.Since = c.Since
		}
	}
	h.mu.Unlock()

	list := make([]Presence, 0, len(byAccount))
	for _, p := range byAccount {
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
func (h *Hub) MessageDeleted(m core.Message, audience []int64) { h.send(Deleted{m}, audience) }
func (h *Hub) ProjectEvent(e core.ProjectEvent, audience []int64) {
	h.send(ProjectActivity{e}, audience)
}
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
