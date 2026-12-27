// Package ormtornet ansluter till Ormtornet, ett spel som körs på en
// egen server (tornväktaren). För den ser varje spelare i Kodbox ut som
// ännu en webbläsare: samma frågor över https och samma JSON över en
// WebSocket.
//
// Paketet kan inga regler. Det skickar drag och tar emot läget, och
// tornet avgör allt. All text från tornet rensas när den läses in (Text),
// så att den går att visa som den är.
//
// Inget om kontot i Kodbox lämnar servern: tornet ger vandraren ett namn,
// och märket som ger tillbaka samma vandrare är slumpat.
package ormtornet

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Protocol är tornets protokoll som klienten är skriven för (version.go i
// Ormtornet). Tornet säger sitt först av allt.
const Protocol = 2

// Felen är skrivna så att de kan visas direkt för användaren.
var (
	ErrNoAnswer = errors.New("Ormtornets server svarar inte, försök igen om en stund")
	ErrBusy     = errors.New("för många frågor från Kodbox just nu, försök igen om en stund")
	ErrFull     = errors.New("det finns inte plats för fler torn just nu")
	ErrTooMany  = errors.New("Kodbox har redan startat så många torn som går just nu, gå in i ett som väntar eller försök igen senare")
	ErrBook     = errors.New("boken ligger i tornen, och just nu finns det inget torn att läsa den i")
	ErrClosed   = errors.New("tornet är stängt")
	ErrRefused  = errors.New("Ormtornets server släpper inte in Kodbox (adressen i origin är inte godkänd där)")
	ErrProtocol = errors.New("tornet har en annan version än Kodbox förstår, så Kodbox behöver uppdateras")
)

// hallFor är hur länge en hämtad lista över tornen gäller. Alla i Kodbox
// delar IP-adress hos tornväktaren, så listan hämtas en gång för alla.
const hallFor = 3 * time.Second

// Client pratar med en tornväktare. Den delas av alla sessioner.
type Client struct {
	base   *url.URL
	origin string
	http   *http.Client

	// RetryWait är pausen innan en bruten förbindelse försöks igen.
	RetryWait time.Duration
	// WriteWait är hur länge ett meddelande till tornet får ta att skicka.
	WriteWait time.Duration

	mu      sync.Mutex
	hall    Hall
	hallErr error
	hallAt  time.Time

	bookMu sync.Mutex
	book   *Book
	bookAt time.Time
}

// New ger en klient för tornväktaren på adressen server, till exempel
// https://example.org/ormtornet. origin är adressen Kodbox uppger, som
// tornväktaren måste ha godkänt (-origins).
func New(server, origin string) (*Client, error) {
	base, err := url.Parse(strings.TrimRight(server, "/"))
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, fmt.Errorf("ormtornet: %q är ingen adress som börjar med https://", server)
	}
	if o, err := url.Parse(origin); err != nil || o.Scheme == "" || o.Host == "" {
		return nil, fmt.Errorf("ormtornet: origin %q ska vara en adress som ssh://kodbox", origin)
	}
	return &Client{base: base, origin: origin, RetryWait: 2 * time.Second, WriteWait: 10 * time.Second, http: &http.Client{
		Timeout: 15 * time.Second,
		// Tornets nyckel ska aldrig följa med till en annan adress.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Hall är salen: alla torn som finns just nu.
type Hall struct {
	Towers []Tower `json:"torn"`
	Room   int     `json:"plats"` // hur många nya torn som får plats
}

// Tower är ett torn i salen.
type Tower struct {
	Code     string `json:"kod"`
	Key      string `json:"nyckel"`
	Name     Text   `json:"namn"`
	Phase    string `json:"fas"`
	Round    int    `json:"runda"`
	StartsIn int    `json:"start_om"`
	Humans   int    `json:"manniskor"`
	AI       int    `json:"ai"`
	Free     int    `json:"lediga"`
	Open     bool   `json:"oppen"`
	People   []struct {
		Name Text `json:"namn"`
	} `json:"vandrare"`
}

// Hall hämtar listan över tornen, eller ger den som nyss hämtades.
func (c *Client) Hall(ctx context.Context) (Hall, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.hallAt) < hallFor {
		return c.hall, c.hallErr
	}
	// Frågan är för alla, så att den som lämnar salen inte avbryter den
	// för någon annan.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var hall Hall
	c.hallErr = c.ask(ctx, http.MethodGet, "/torn", "", nil, &hall)
	c.hall, c.hallAt = hall, time.Now()
	return c.hall, c.hallErr
}

// Open startar ett nytt torn. Det har inget namn förrän det svarar.
func (c *Client) Open(ctx context.Context) (Tower, error) {
	var t Tower
	err := c.ask(ctx, http.MethodPost, "/nytt", "", map[string]string{"sprak": "sv"}, &t)
	if err == nil && (t.Code == "" || t.Key == "") {
		err = ErrNoAnswer
	}
	if errors.Is(err, ErrBusy) {
		err = ErrTooMany
	}
	c.mu.Lock()
	c.hallAt = time.Time{} // det nya tornet ska synas genast
	c.mu.Unlock()
	return t, err
}

// maxReply är det största svar som läses på en vanlig fråga.
const maxReply = 1 << 20

func (c *Client) ask(ctx context.Context, method, path, key string, body, reply any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, r)
	if err != nil {
		return ErrNoAnswer
	}
	req.Header.Set("Origin", c.origin)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("X-Ormtornet-Nyckel", key)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return ErrNoAnswer
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxReply))
	if err != nil {
		return ErrNoAnswer
	}
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden:
		return ErrRefused
	case http.StatusTooManyRequests:
		return ErrBusy
	case http.StatusGone:
		return ErrClosed
	case http.StatusNotFound:
		// Bara ett torn kan vara borta. Finns inte salen är adressen fel.
		if key != "" {
			return ErrClosed
		}
		return ErrNoAnswer
	case http.StatusServiceUnavailable:
		var why struct {
			Fel string `json:"fel"`
		}
		if json.Unmarshal(data, &why); why.Fel == "full" {
			return ErrFull
		}
		return ErrNoAnswer
	default:
		return ErrNoAnswer
	}
	if reply == nil {
		return nil
	}
	if json.Unmarshal(data, reply) != nil {
		return ErrNoAnswer
	}
	return nil
}

// Wanderer är den som går in i tornen från en session. Namnet ger tornet.
// Mark är hemligt och visar att det är samma vandrare som kommer
// tillbaka, och Page att det är samma session.
type Wanderer struct{ Name, Mark, Page string }

func NewWanderer() Wanderer { return Wanderer{Mark: rand.Text(), Page: rand.Text()} }
