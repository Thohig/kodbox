// Package party är den gemensamma vandringen i Ormtornet: en chattkanal
// styr en vandrare ihop och röstar om varje drag. Den finns på servern och
// hör inte till någons session. Reglerna finns bara i tornet.
package party

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"kodbox/internal/ormtornet"
)

var (
	ErrNone    = errors.New("ingen vandring pågår här. Starta en med /torn")
	ErrHere    = errors.New("vandringen pågår redan. Rösta med till exempel /norr eller /ta")
	ErrOther   = errors.New("det pågår redan en gemensam vandring i en annan kanal. Vänta tills den är slut")
	ErrLobby   = errors.New("vandringen har inte börjat än")
	ErrChosen  = errors.New("draget är redan valt. Vänta på nästa runda")
	ErrDoor    = errors.New("där finns ingen dörr")
	ErrWaiting = errors.New("vandraren är inte kvar i tornet. Vänta på slutet")
	ErrStop    = errors.New("bara den som startade vandringen, eller den som får ta bort rader här, kan avsluta den")
)

const (
	silentRounds = 10               // så många rundor utan en enda röst, sedan är det slut
	longest      = 45 * time.Minute // en vandring som aldrig tar slut
	margin       = 3 * time.Second  // draget skickas så här långt före rundans slut
	recent       = 2                // den som har röstat de senaste rundorna väntar man på
)

// Pace är hur länge rösterna samlas in.
type Pace struct {
	Window time.Duration // efter rundans första röst
	Grace  time.Duration // när alla som brukar rösta har gjort det
}

var DefaultPace = Pace{Window: 5 * time.Second, Grace: 2 * time.Second}

// Vote är ett drag och de som vill ha det.
type Vote struct {
	Act   string
	Names []string
}

// View är vandringen som kanalen ser den just nu.
type View struct {
	Starter  string
	State    ormtornet.State
	Got      bool // tornet har svarat med ett läge
	Room     ormtornet.RoomSeen
	Happened []string // vad som hände senast
	Answer   string   // varför det valda draget inte gick
	Votes    []Vote   // det drag som leder står först
	Chosen   string   // draget som är skickat
	Last     []Vote   // rösterna i förra rundan, tomt om ingen röstade
	Deadline time.Time
	Lost     bool // förbindelsen är bruten och försöks igen
}

type ballot struct {
	account int64
	name    string
	act     string
}

type walk struct {
	channel int64
	starter int64
	name    string
	play    *ormtornet.Play
	stop    context.CancelFunc
	why     string // varför den avslutades i förtid
	closing bool   // Kodbox stängs, så ingen rad ska skrivas
	wake    chan struct{}

	view     View
	ballots  []ballot // i den ordning de kom
	voted    map[int64]int
	decideAt time.Time
	silent   int
	readyAt  time.Time
}

// Manager håller den vandring som pågår. Det finns högst en åt gången,
// eftersom alla i Kodbox delar på platserna i tornet.
type Manager struct {
	client *ormtornet.Client
	pace   Pace
	notify func(channelID, starterID int64)                      // något i vandringen har ändrats
	post   func(starterID, channelID int64, body, detail string) // en rad i kanalen

	mu  sync.Mutex
	cur *walk
}

func New(client *ormtornet.Client, pace Pace, notify func(channelID, starterID int64), post func(starterID, channelID int64, body, detail string)) *Manager {
	if pace.Window == 0 {
		pace = DefaultPace
	}
	return &Manager{client: client, pace: pace, notify: notify, post: post}
}

// Start reser ett nytt torn och går in i det för kanalens räkning. Den
// väntar på att tornet svarar. Behörigheten kontrolleras av anroparen.
func (m *Manager) Start(channelID, accountID int64, name string) error {
	m.mu.Lock()
	if m.cur != nil {
		defer m.mu.Unlock()
		if m.cur.channel == channelID {
			return ErrHere
		}
		return ErrOther
	}
	ctx, stop := context.WithTimeout(context.Background(), longest)
	w := &walk{channel: channelID, starter: accountID, name: name, stop: stop, wake: make(chan struct{}, 1),
		voted: map[int64]int{}, view: View{Starter: name}}
	m.cur = w
	m.mu.Unlock()

	tower, err := m.client.Open(ctx)
	if err != nil {
		stop()
		m.mu.Lock()
		m.cur = nil
		m.mu.Unlock()
		return err
	}
	w.play = m.client.Enter(tower, ormtornet.NewWanderer())
	m.post(accountID, channelID, "startade en gemensam vandring. Rösta om varje drag, till exempel /norr.", "")
	go m.run(ctx, w)
	return nil
}

// Stop avslutar vandringen i kanalen. moderator: aktören får ta bort
// rader i kanalen.
func (m *Manager) Stop(channelID, accountID int64, name string, moderator bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.cur
	if w == nil || w.channel != channelID {
		return ErrNone
	}
	if w.starter != accountID && !moderator {
		return ErrStop
	}
	w.why = "lämnade tornet i förtid"
	if w.starter != accountID {
		w.why = "fick vandringen avslutad av " + name
	}
	w.stop()
	return nil
}

// Close lämnar tornet när programmet stängs.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cur != nil {
		m.cur.closing = true
		m.cur.stop()
	}
}

// View är vandringen i kanalen, eller nil om ingen pågår där.
func (m *Manager) View(channelID int64) *View {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cur == nil || m.cur.channel != channelID {
		return nil
	}
	v := m.cur.view
	v.Votes = tally(m.cur.ballots)
	return &v
}

// tally räknar rösterna. Flest först, och vid lika det drag som fick sin
// första röst först.
func tally(ballots []ballot) []Vote {
	var votes []Vote
	for _, b := range ballots {
		i := slices.IndexFunc(votes, func(v Vote) bool { return v.Act == b.act })
		if i < 0 {
			i, votes = len(votes), append(votes, Vote{Act: b.act})
		}
		votes[i].Names = append(votes[i].Names, b.name)
	}
	slices.SortStableFunc(votes, func(a, b Vote) int { return len(b.Names) - len(a.Names) })
	return votes
}

var directions = map[string]int{ormtornet.ActNorth: 0, ormtornet.ActEast: 1, ormtornet.ActSouth: 2, ormtornet.ActWest: 3}

// Here är rummet vandraren står i.
func Here(st ormtornet.State) (ormtornet.Room, bool) {
	me, _ := st.Me()
	for _, r := range st.Rooms {
		if r.X == me.X && r.Y == me.Y {
			return r, true
		}
	}
	return ormtornet.Room{}, false
}

// Vote röstar på rundans drag. Det går att ändra sig tills draget är valt.
func (m *Manager) Vote(channelID, accountID int64, name, act string) error {
	if m == nil {
		return ErrNone
	}
	changed, err := m.vote(channelID, accountID, name, act)
	if changed {
		m.changed(channelID)
	}
	return err
}

func (m *Manager) vote(channelID, accountID int64, name, act string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.cur
	if w == nil || w.channel != channelID {
		return false, ErrNone
	}
	st := w.view.State
	if !w.view.Got || st.Phase != ormtornet.PhasePlay {
		return false, ErrLobby
	}
	if me, _ := st.Me(); me.Status != ormtornet.StatusIn {
		return false, ErrWaiting
	}
	if w.view.Chosen != "" {
		return false, ErrChosen
	}
	if way, ok := directions[act]; ok && !st.Blind() {
		if r, known := Here(st); known && !r.Doors[way] && r.Exit != way {
			return false, ErrDoor
		}
	}
	first := len(w.ballots) == 0
	i := slices.IndexFunc(w.ballots, func(b ballot) bool { return b.account == accountID })
	if i >= 0 {
		if w.ballots[i].act == act {
			return false, nil
		}
		w.ballots = slices.Delete(slices.Clone(w.ballots), i, i+1)
	}
	w.ballots = append(w.ballots, ballot{accountID, name, act})
	w.voted[accountID] = st.Round
	w.silent = 0

	now := time.Now()
	if first {
		w.decideAt = now.Add(m.pace.Window)
		if last := w.view.Deadline.Add(-margin); st.DeadlineMs > 0 && last.Before(w.decideAt) {
			w.decideAt = last
		}
	}
	// Är alla som brukar rösta klara behöver ingen vänta. En ensam röst
	// räcker inte: då ska någon annan hinna säga emot.
	waiting, voters := false, 0
	for account, round := range w.voted {
		if round < st.Round-recent {
			continue
		}
		voters++
		waiting = waiting || !slices.ContainsFunc(w.ballots, func(b ballot) bool { return b.account == account })
	}
	if soon := now.Add(m.pace.Grace); voters > 1 && !waiting && soon.Before(w.decideAt) {
		w.decideAt = soon
	}
	w.poke()
	return true, nil
}

func (w *walk) poke() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) changed(channelID int64) {
	m.mu.Lock()
	var starter int64
	if m.cur != nil && m.cur.channel == channelID {
		starter = m.cur.starter
	}
	m.mu.Unlock()
	if starter != 0 {
		m.notify(channelID, starter)
	}
}

func (m *Manager) run(ctx context.Context, w *walk) {
	body, detail := "", ""
	defer func() {
		w.stop()
		w.play.Close()
		for range w.play.Events() { // släpp det som väntar på att bli läst
		}
		m.mu.Lock()
		if body == "" {
			if body = w.why; body == "" {
				body = "lämnade tornet. Vandringen tog för lång tid"
			}
			body += "."
		}
		closing := w.closing
		m.cur = nil
		m.mu.Unlock()
		if closing {
			return
		}
		m.post(w.starter, w.channel, body, detail)
		m.notify(w.channel, w.starter)
	}()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		m.mu.Lock()
		wait := time.Hour
		if !w.decideAt.IsZero() {
			wait = max(time.Until(w.decideAt), 0)
		}
		m.mu.Unlock()
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
			continue
		case <-timer.C:
			m.decide(w)
		case event, open := <-w.play.Events():
			if !open {
				body = "kom inte längre. Tornet svarar inte."
				return
			}
			if ended, ok := event.(ormtornet.Ended); ok {
				body = "kom inte längre: " + ended.Reason
				return
			}
			m.mu.Lock()
			over := w.receive(event)
			if over {
				body, detail = result(w.view.State)
			} else if w.silent >= silentRounds {
				w.why = fmt.Sprintf("lämnade tornet. Ingen hade röstat på %d rundor", silentRounds)
				over = true
			}
			m.mu.Unlock()
			if over {
				return
			}
		}
		m.notify(w.channel, w.starter)
	}
}

// decide skickar draget som flest vill ha.
func (m *Manager) decide(w *walk) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w.decideAt.IsZero() || time.Now().Before(w.decideAt) {
		return
	}
	if w.view.Lost {
		w.decideAt = time.Now().Add(time.Second) // tornet hör inget just nu
		return
	}
	w.decideAt = time.Time{}
	if votes := tally(w.ballots); len(votes) > 0 {
		w.view.Chosen, w.view.Answer = votes[0].Act, ""
		w.play.Act(votes[0].Act)
	}
}

// receive tar emot en händelse från tornet. Svaret är sant när vandringen
// är slut.
func (w *walk) receive(event any) bool {
	v := &w.view
	switch event := event.(type) {
	case ormtornet.State:
		me, _ := event.Me()
		if event.Phase == ormtornet.PhasePlay && (event.Round != v.State.Round || v.State.Phase != event.Phase) {
			if v.State.Phase == event.Phase && len(w.ballots) == 0 && me.Status == ormtornet.StatusIn {
				w.silent++
			}
			v.Last = nil
			if v.State.Phase == event.Phase && v.Chosen != "" {
				v.Last = tally(w.ballots)
			}
			w.fresh()
			v.Answer = ""
		}
		if event.Phase == ormtornet.PhaseLobby && !me.Ready && time.Since(w.readyAt) > 2*time.Second {
			w.readyAt = time.Now()
			w.play.Ready()
		}
		v.State, v.Got, v.Lost = event, true, false
		v.Deadline = time.Now().Add(time.Duration(event.DeadlineMs) * time.Millisecond)
		return event.Phase == ormtornet.PhaseEnd
	case ormtornet.RoomSeen:
		if event.Stayed {
			v.Room.Here, v.Room.Heard = event.Now, event.Heard
		} else {
			v.Room = event
		}
	case ormtornet.Round:
		v.Happened = nil
		for _, c := range event.Cards {
			v.Happened = append(v.Happened, cardText(c))
		}
		for _, l := range event.Lines {
			v.Happened = append(v.Happened, string(l.Text))
		}
	case ormtornet.Shown:
		v.Happened = append(slices.Clone(v.Happened), cardText(event.Card))
	case ormtornet.Answer:
		v.Answer = string(event.Text)
		if !event.Next {
			w.fresh() // draget gick inte, så rösta om
		}
	case ormtornet.Lost:
		v.Lost = true
	}
	return false
}

func (w *walk) fresh() {
	w.ballots, w.decideAt, w.view.Chosen = nil, time.Time{}, ""
}

func cardText(c ormtornet.Card) string {
	if c.Text == "" {
		return string(c.Title)
	}
	return string(c.Title) + ": " + string(c.Text)
}

// result är raden i chatten om hur det gick, och placeringen under den.
func result(st ormtornet.State) (body, detail string) {
	me, _ := st.Me()
	how, winners := "", []string{}
	var lines []string
	for _, r := range st.Results {
		mark, end := "  ", "dog i tornet"
		switch {
		case r.Status == ormtornet.StatusOut || r.Saved:
			end = fmt.Sprintf("kom ut med %d guld", max(r.Treasure, 0))
		case r.Status == ormtornet.StatusLost:
			end = "hann inte ut"
		}
		if r.Winner {
			mark = "★ "
		}
		if r.Name == me.Name {
			how = string(r.Name) + " " + end
			if r.Winner {
				how += " och vann"
			}
		} else if r.Winner {
			winners = append(winners, fmt.Sprintf("%s (%d guld)", r.Name, r.Treasure))
		}
		lines = append(lines, mark+string(r.Name)+" "+end)
	}
	body = "ledde kanalen genom Ormtornet. "
	if how != "" {
		body += how + "."
	}
	if len(winners) > 0 {
		body += " Vann gjorde " + strings.Join(winners, " och ") + "."
	}
	return strings.TrimSpace(body), strings.Join(lines, "\n")
}
