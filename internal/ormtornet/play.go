package ormtornet

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// maxMessage är det största meddelande som tas emot. Slutet av en
// vandring bär med sig reprisen och allas böcker.
const maxMessage = 8 << 20

// pulseEvery är hur ofta tornet får veta att någon är kvar. En förbindelse
// som är död utan att ha stängts märks också då.
const pulseEvery = time.Minute

// Play är en vandrares plats i ett torn. Bryts förbindelsen ansluter den
// igen som samma vandrare, tills Close anropas eller tornet säger nej.
type Play struct {
	client *Client
	tower  Tower
	events chan any
	out    chan []byte
	ctx    context.Context
	stop   context.CancelFunc

	mu  sync.Mutex
	who Wanderer
}

// Enter går in i tornet. Händelserna kommer på Events.
func (c *Client) Enter(t Tower, who Wanderer) *Play {
	p := &Play{client: c, tower: t, who: who, events: make(chan any, 64), out: make(chan []byte, 16)}
	p.ctx, p.stop = context.WithCancel(context.Background())
	go p.run()
	return p
}

// Events ger det tornet skickar. Kanalen stängs när platsen är slut.
func (p *Play) Events() <-chan any { return p.events }

// Close lämnar tornet.
func (p *Play) Close() { p.stop() }

// Act väljer rundans drag. Det går att ändra tills rundan avgörs.
func (p *Play) Act(action string) { p.send(map[string]any{"t": "act", "a": action}) }

// Ready är rösten för att börja, och i slutet för att gå tillbaka till
// lobbyn.
func (p *Play) Ready() { p.send(map[string]any{"t": "ready"}) }

// Wish önskar en klass i lobbyn, eller tar tillbaka önskan med "".
func (p *Play) Wish(class string) { p.send(map[string]any{"t": "onska", "name": class}) }

// VoteAI är rösten om hur många AI-spelare som ska vara med.
func (p *Play) VoteAI(n int) { p.send(map[string]any{"t": "ai", "m": n}) }

// AskJourney ber om de tidigare rundorna. De kommer som en Journey.
func (p *Play) AskJourney() { p.send(map[string]any{"t": "vandring"}) }

// send lägger ett meddelande i kön utan att vänta. Är förbindelsen bruten
// ska ett gammalt drag inte skickas senare, så kön töms då.
func (p *Play) send(m map[string]any) {
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	select {
	case p.out <- b:
	default:
	}
}

func (p *Play) wanderer() Wanderer {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.who
}

// emit ger händelsen till sessionen. Svaret är falskt när platsen lämnats.
func (p *Play) emit(event any) bool {
	select {
	case p.events <- event:
		return true
	case <-p.ctx.Done():
		return false
	}
}

func (p *Play) run() {
	defer close(p.events)
	defer p.stop()
	for {
		ended, reason := p.connect()
		if ended {
			p.emit(Ended{reason})
			return
		}
		if p.ctx.Err() != nil {
			return
		}
		// Bruten. En fråga till tornet säger om det finns kvar.
		if err := p.probe(); errors.Is(err, ErrClosed) || errors.Is(err, ErrRefused) {
			p.emit(Ended{err.Error()})
			return
		}
		if !p.emit(Lost{}) {
			return
		}
		select {
		case <-time.After(p.client.RetryWait):
		case <-p.ctx.Done():
			return
		}
		for len(p.out) > 0 {
			<-p.out
		}
	}
}

func (p *Play) probe() error {
	ctx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
	defer cancel()
	return p.client.ask(ctx, http.MethodGet, "/"+url.PathEscape(p.tower.Code)+"/intro", p.tower.Key, nil, nil)
}

// connect håller en förbindelse tills den bryts. ended: tornet sa nej
// eller stängde, och då säger reason varför.
func (p *Play) connect() (ended bool, reason string) {
	u := *p.client.base
	u.Scheme = map[string]string{"https": "wss", "http": "ws"}[u.Scheme]
	u = *u.JoinPath(p.tower.Code, "ws")
	u.RawQuery = url.Values{"nyckel": {p.tower.Key}}.Encode()
	cfg, err := websocket.NewConfig(u.String(), p.client.origin)
	if err != nil {
		return true, ErrNoAnswer.Error()
	}
	ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
	ws, err := cfg.DialContext(ctx)
	cancel()
	if err != nil {
		return false, ""
	}
	ws.MaxPayloadBytes = maxMessage

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-done:
		case <-p.ctx.Done():
		}
		ws.Close() // släpper också läsningen nedan
	}()

	who := p.wanderer()
	join, _ := json.Marshal(map[string]string{"t": "join", "name": who.Name, "sprak": "sv", "sida": who.Page, "marke": who.Mark})
	go p.write(ws, join, done)

	for {
		var raw []byte
		if websocket.Message.Receive(ws, &raw) != nil {
			return false, ""
		}
		switch event := decode(raw).(type) {
		case nil:
		case Ended:
			return true, event.Reason
		case State:
			if me, ok := event.Me(); ok && me.Name != "" {
				p.mu.Lock()
				p.who.Name = string(me.Name)
				p.mu.Unlock()
			}
			if !p.emit(event) {
				return false, ""
			}
		default:
			if !p.emit(event) {
				return false, ""
			}
		}
	}
}

// write skickar det som ligger i kön, och en puls då och då som visar att
// någon är här och märker om förbindelsen är död.
func (p *Play) write(ws *websocket.Conn, first []byte, done <-chan struct{}) {
	pulse := time.NewTicker(pulseEvery)
	defer pulse.Stop()
	for b := first; ; {
		ws.SetWriteDeadline(time.Now().Add(p.client.WriteWait))
		if websocket.Message.Send(ws, string(b)) != nil {
			ws.Close()
			return
		}
		// Gränsen gäller också svaren på tornets ping, som skickas från
		// läsningen. Står den kvar bryts förbindelsen vid nästa ping.
		ws.SetWriteDeadline(time.Time{})
		select {
		case b = <-p.out:
		case <-pulse.C:
			b = []byte(`{"t":"puls"}`)
		case <-done:
			return
		}
	}
}
