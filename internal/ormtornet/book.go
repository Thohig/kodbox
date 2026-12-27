package ormtornet

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// bookFor är hur länge en hämtad bok gäller. Den ändras bara när
// Ormtornet får en ny version.
const bookFor = time.Hour

// Book är Vandrarens bok, som säger hur spelet fungerar. Den är samma för
// alla och kommer från tornet, så att den alltid stämmer med reglerna.
type Book struct {
	Basics  []Card
	Classes []Class
	Pages   []BookPage
}

// BookPage är en avdelning med kort.
type BookPage struct {
	Title, Intro string
	Cards        []BookCard
}

type BookCard struct {
	Title  Text   `json:"rubrik"`
	Text   Text   `json:"text"`
	About  Text   `json:"om"`
	Trace  Text   `json:"spar"`
	Curse  Text   `json:"forbannelse"`
	Turned Text   `json:"vander"`
	Parts  []Text `json:"delar"`
}

// Book hämtar boken från tornet t. Alla i Kodbox delar den.
func (c *Client) Book(ctx context.Context, t Tower) (Book, error) {
	c.bookMu.Lock()
	defer c.bookMu.Unlock()
	if c.book != nil && time.Since(c.bookAt) < bookFor {
		return *c.book, nil
	}
	if t.Code == "" {
		return Book{}, ErrBook
	}
	var raw struct {
		Classes []Class    `json:"klasser"`
		Items   []BookCard `json:"foremal"`
		Combos  []BookCard `json:"kombinationer"`
		Beasts  []BookCard `json:"varelser"`
		Traps   []BookCard `json:"fallor"`
		Deck    []BookCard `json:"leken"`
		Events  []BookCard `json:"handelser"`
		Serpent []BookCard `json:"ormen"`
	}
	var page struct {
		Texts map[string]Text `json:"texter"`
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	at := "/" + url.PathEscape(t.Code)
	if err := c.ask(ctx, http.MethodGet, at+"/bok?sprak=sv", t.Key, nil, &raw); err != nil {
		return Book{}, err
	}
	if err := c.ask(ctx, http.MethodGet, at+"/texter/spelarsidan.json?sprak=sv", t.Key, nil, &page); err != nil {
		return Book{}, err
	}
	b := Book{Classes: raw.Classes}
	for _, id := range strings.Fields(string(page.Texts["bok_grunder"])) {
		if text := page.Texts["bok_"+id]; text != "" {
			b.Basics = append(b.Basics, Card{Title: page.Texts["bok_"+id+"_rubrik"], Text: text})
		}
	}
	for _, p := range []struct {
		id, title string
		cards     []BookCard
	}{
		{"foremal", "Föremål", raw.Items}, {"kombinationer", "Kombinationer", raw.Combos}, {"varelser", "Varelser", raw.Beasts},
		{"fallor", "Fällor", raw.Traps}, {"leken", "Rummens lek", raw.Deck}, {"handelser", "Händelser", raw.Events}, {"ormen", "Ormen", raw.Serpent},
	} {
		if len(p.cards) > 0 {
			b.Pages = append(b.Pages, BookPage{Title: p.title, Intro: string(page.Texts["bok_"+p.id+"_inledning"]), Cards: p.cards})
		}
	}
	c.book, c.bookAt = &b, time.Now()
	return b, nil
}
