package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"kodbox/internal/core"
)

// filmPace är hur länge varje bild visas.
const filmPace = 200 * time.Millisecond

type filmTick struct{ owner *chat }

// film är en film som spelas i chatten just nu.
type film struct {
	frames []string
	at     int
}

// playFilm börjar spela en film som just har kommit. Medan den spelas är
// radens Detail bilden som visas; efteråt är det den sista, som också är
// den som sparas.
func (c *chat) playFilm(m core.Message) tea.Cmd {
	if len(m.Frames) < 2 {
		return nil
	}
	for i := range c.messages {
		if c.messages[i].ID != m.ID {
			continue
		}
		c.messages[i].Frames = nil
		c.messages[i].Detail = m.Frames[0]
		c.linesDirty = true
		if c.films == nil {
			c.films = map[int64]*film{}
		}
		c.films[m.ID] = &film{frames: m.Frames}
		return c.filmClock()
	}
	return nil // en annan kanal
}

// filmClock startar klockan om den inte redan går. Den driver alla filmer.
func (c *chat) filmClock() tea.Cmd {
	if c.filmTimer {
		return nil
	}
	c.filmTimer = true
	return tea.Tick(filmPace, func(time.Time) tea.Msg { return filmTick{c} })
}

// nextFrames byter bild i alla filmer. En film slutar i förtid om raden
// har tagits bort eller om man har bytt kanal.
func (c *chat) nextFrames() tea.Cmd {
	c.filmTimer = false
	shown := map[int64]bool{}
	for i := range c.messages {
		m := &c.messages[i]
		f := c.films[m.ID]
		if f == nil || m.Deleted {
			continue
		}
		f.at++
		m.Detail, c.linesDirty = f.frames[f.at], true
		shown[m.ID] = f.at < len(f.frames)-1
	}
	for id := range c.films {
		if !shown[id] {
			delete(c.films, id)
		}
	}
	if len(c.films) == 0 {
		return nil
	}
	return c.filmClock()
}
