package hub

import (
	"errors"
	"testing"
	"time"

	"kodbox/internal/core"
)

var (
	åsa = core.Account{ID: 1, Name: "Åsa"}
	bo  = core.Account{ID: 2, Name: "Bo"}
)

func join(t *testing.T, h *Hub, a core.Account, fp string) *Client {
	t.Helper()
	c, err := h.Join(a, fp)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func kicked(c *Client) bool {
	select {
	case <-c.Done():
		return true
	default:
		return false
	}
}

func drain(c *Client) (events []any) {
	for {
		select {
		case e := <-c.Events:
			events = append(events, e)
		default:
			return events
		}
	}
}

func TestSessionLimits(t *testing.T) {
	h := New(3, 2)
	join(t, h, åsa, "a1")
	second := join(t, h, åsa, "a2")
	if _, err := h.Join(åsa, "a3"); !errors.Is(err, ErrTooManySessions) {
		t.Fatalf("tredje sessionen för samma konto: %v", err)
	}
	join(t, h, bo, "b1")
	if _, err := h.Join(core.Account{ID: 3, Name: "Cia"}, "c1"); !errors.Is(err, ErrFull) {
		t.Fatalf("över totalgränsen: %v", err)
	}
	h.Leave(second)
	h.Leave(second) // två Leave ska inte ställa till något
	join(t, h, åsa, "a3")
}

func TestOnline(t *testing.T) {
	h := New(10, 5)
	a1 := join(t, h, åsa, "a1")
	a1.Since = time.Now().Add(-time.Hour)
	join(t, h, bo, "b1")
	join(t, h, åsa, "a2")

	online := h.Online()
	if len(online) != 2 || online[0].Name != "Åsa" || online[0].Sessions != 2 || online[1].Name != "Bo" {
		t.Fatalf("Online = %+v", online)
	}
	h.Leave(a1)
	if online := h.Online(); len(online) != 2 || online[1].Sessions+online[0].Sessions != 2 {
		t.Fatalf("efter Leave: %+v", online)
	}
}

func TestBroadcast(t *testing.T) {
	h := New(10, 5)
	a := join(t, h, åsa, "a1")
	b := join(t, h, bo, "b1")
	drain(a)
	drain(b)

	h.MessagePosted(core.Message{ID: 7, Body: "hej"}, nil)
	for _, c := range []*Client{a, b} {
		events := drain(c)
		if p, ok := events[0].(Posted); len(events) != 1 || !ok || p.ID != 7 {
			t.Fatalf("%s fick %+v", c.Name, events)
		}
	}
}

func TestSlowClientIsDroppedAndOthersAreNotHeldUp(t *testing.T) {
	h := New(10, 5)
	slow := join(t, h, åsa, "a1")
	fast := join(t, h, bo, "b1")

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < queueSize*3; i++ {
			h.MessagePosted(core.Message{ID: int64(i)}, nil)
			drain(fast) // den snabba läser, den långsamma läser aldrig
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("utskicket fastnade på den långsamma klienten")
	}
	if !kicked(slow) {
		t.Fatal("den långsamma klienten kopplades inte ner")
	}
	if kicked(fast) {
		t.Fatal("den snabba klienten kopplades ner")
	}
}

func TestKicks(t *testing.T) {
	h := New(10, 5)
	a1 := join(t, h, åsa, "a1")
	a2 := join(t, h, åsa, "a2")
	b := join(t, h, bo, "b1")

	h.KeyRemoved("a2")
	if kicked(a1) || !kicked(a2) || kicked(b) {
		t.Fatal("KeyRemoved ska bara bryta sessionen med den nyckeln")
	}
	h.AccountDisabled(åsa.ID)
	if !kicked(a1) || kicked(b) {
		t.Fatal("AccountDisabled ska bryta kontots alla sessioner och inga andra")
	}
	if a1.Reason() == "" {
		t.Fatal("ingen förklaring")
	}
}

func TestDraftsReachOthersButAreNeverWorthAKick(t *testing.T) {
	h := New(10, 5)
	åsa, _ := h.Join(core.Account{ID: 1, Name: "Åsa"}, "a")
	bo, _ := h.Join(core.Account{ID: 2, Name: "Bo"}, "b")
	drain := func(c *Client) (drafts []Drafting) {
		for {
			select {
			case e := <-c.Events:
				if d, ok := e.(Drafting); ok {
					drafts = append(drafts, d)
				}
			default:
				return drafts
			}
		}
	}
	drain(åsa)
	drain(bo)

	h.Draft(åsa, 7, "hej\x1b[31m på\tdig", nil)
	got := drain(bo)
	want := Drafting{Session: åsa.ID, AccountID: 1, Name: "Åsa", ChannelID: 7, Text: "hej[31m på dig"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("Bo fick %+v, väntade %+v", got, want)
	}
	if len(drain(åsa)) != 0 {
		t.Fatal("den som skriver ska inte få sitt eget utkast")
	}

	// En session som har lämnat syns inte.
	gone, _ := h.Join(core.Account{ID: 3, Name: "Cia"}, "c")
	h.Leave(gone)
	drain(bo)
	h.Draft(gone, 7, "spöke", nil)
	if len(drain(bo)) != 0 {
		t.Fatal("en session som inte är inne fick skicka utkast")
	}

	// Hur många utkast som än kommer blir Bo inte nedkopplad, och det
	// finns plats kvar i kön för riktiga rader.
	for i := 0; i < queueSize*3; i++ {
		h.Draft(åsa, 7, "skriver och skriver", nil)
	}
	if kicked(bo) {
		t.Fatal("utkast kopplade ner en session")
	}
	if free := cap(bo.Events) - len(bo.Events); free < draftRoom-1 {
		t.Fatalf("utkasten fyllde kön, bara %d platser kvar", free)
	}
	h.MessagePosted(core.Message{ID: 1}, nil)
	if kicked(bo) {
		t.Fatal("en riktig rad efter många utkast kopplade ner sessionen")
	}
}

func TestAudienceLimitsWhoHears(t *testing.T) {
	h := New(10, 5)
	åsa, _ := h.Join(core.Account{ID: 1, Name: "Åsa"}, "a")
	bo, _ := h.Join(core.Account{ID: 2, Name: "Bo"}, "b")
	cia, _ := h.Join(core.Account{ID: 3, Name: "Cia"}, "c")
	count := func(c *Client) (n int) {
		for {
			select {
			case e := <-c.Events:
				if _, presence := e.(PresenceChanged); !presence {
					n++
				}
			default:
				return n
			}
		}
	}
	for _, c := range []*Client{åsa, bo, cia} {
		count(c)
	}

	members := []int64{1, 2}
	h.MessagePosted(core.Message{ID: 1}, members)
	h.MessageDeleted(core.Message{ID: 1}, members)
	h.ProjectEvent(core.ProjectEvent{ID: 1}, members)
	h.Draft(åsa, 7, "hemligt", members)
	h.AccountChanged(2)
	if a, b, c := count(åsa), count(bo), count(cia); a != 3 || b != 5 || c != 0 {
		t.Fatalf("Åsa fick %d, Bo %d och Cia %d händelser, väntade 3, 5 och 0", a, b, c)
	}
	h.MessagePosted(core.Message{ID: 2}, []int64{})
	if a, b, c := count(åsa), count(bo), count(cia); a+b+c != 0 {
		t.Fatal("en tom lista ska inte nå någon")
	}
}

// TestDoing: de andra får veta vad kontot gör, från sessionen som
// användes senast, och bara när det ändras.
func TestDoing(t *testing.T) {
	h := New(10, 5)
	first, second, other := join(t, h, åsa, "a1"), join(t, h, åsa, "a2"), join(t, h, bo, "b1")
	h.SetDoing(first, "kodar")
	h.SetDoing(second, "chattar")
	now := time.Now()
	h.mu.Lock()
	first.active, second.active = now.Add(-time.Minute), now
	h.mu.Unlock()
	doing := func() string { return h.Online()[0].Doing }
	if got := doing(); got != "chattar" {
		t.Fatalf("Åsa: %q", got)
	}
	h.mu.Lock()
	first.active = now.Add(time.Minute)
	h.mu.Unlock()
	if got := doing(); got != "kodar" {
		t.Fatalf("efter en tangent i den första: %q", got)
	}
	// Den som är borta gör inget, men kontots andra session räknas.
	h.SetAway(first, "")
	if got := doing(); got != "chattar" {
		t.Fatalf("den ena borta: %q", got)
	}
	h.SetAway(second, "")
	if got := doing(); got != "" {
		t.Fatalf("båda borta: %q", got)
	}
	drain(other)
	h.SetDoing(first, "kodar")
	if events := drain(other); len(events) != 0 {
		t.Fatalf("inget ändrades men det skickades %v", events)
	}
	h.SetDoing(first, "chattar")
	if events := drain(other); len(events) != 1 {
		t.Fatalf("en ändring gav %v", events)
	}
}

// TestArrived: de andra får veta när någon ringer upp, men inte för en
// enhet till, en linje som glappar eller alla som kommer tillbaka efter
// en omstart.
func TestArrived(t *testing.T) {
	h := New(10, 5)
	arrived := func(c *Client) (names []string) {
		for _, e := range drain(c) {
			if a, ok := e.(Arrived); ok {
				names = append(names, a.Name)
			}
		}
		return names
	}
	first := join(t, h, åsa, "a1")
	join(t, h, åsa, "a2")
	b := join(t, h, bo, "b1")
	if got := arrived(first); len(got) != 1 || got[0] != "Bo" {
		t.Fatalf("Åsa fick %v", got)
	}
	if got := arrived(b); len(got) != 0 {
		t.Fatalf("Bo fick veta att han själv kom: %v", got)
	}
	join(t, h, bo, "b2")
	h.Leave(b)
	join(t, h, bo, "b3")
	if got := arrived(first); len(got) != 0 {
		t.Fatalf("en enhet till: %v", got)
	}
	cia := core.Account{ID: 3, Name: "Cia"}
	h.Leave(join(t, h, cia, "c1"))
	arrived(first)
	h.Leave(join(t, h, cia, "c1"))
	if got := arrived(first); len(got) != 0 {
		t.Fatalf("genast tillbaka: %v", got)
	}
	h.mu.Lock()
	h.left[cia.ID] = time.Now().Add(-2 * returnTime)
	h.mu.Unlock()
	h.Leave(join(t, h, cia, "c1"))
	if got := arrived(first); len(got) != 1 {
		t.Fatalf("tillbaka efter en stund: %v", got)
	}
	h.Quiet(time.Minute)
	join(t, h, core.Account{ID: 4, Name: "Dan"}, "d1")
	if got := arrived(first); len(got) != 0 {
		t.Fatalf("efter en omstart: %v", got)
	}
}
