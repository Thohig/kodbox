package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"kodbox/internal/hub"
	"kodbox/internal/ormtornet"
)

// towerSeat är sessionens vandrare i Ormtornet och tornet hen senast gick
// in i. Den följer med över en omstart, så att samma vandrare kommer
// tillbaka. Märket i den är hemligt och lämnar bara Kodbox till tornet.
type towerSeat struct {
	Code, Key string
	Name      string // tornets namn
	Who       ormtornet.Wanderer
	Inside    bool // sessionen står i tornet, och inte i salen
}

func (s towerSeat) tower() ormtornet.Tower {
	return ormtornet.Tower{Code: s.Code, Key: s.Key, Name: ormtornet.Text(s.Name)}
}

// resumeTower kommer tillbaka till tornet, eller salen, efter en omstart.
func resumeTower(e *env, pos Position) screen {
	if pos.Tower != nil {
		e.seat = *pos.Tower
		if e.seat.Inside && e.seat.Code != "" && e.deps.Tower != nil && e.deps.Core.TowerAccess(e.account.ID) == nil {
			return enterTower(e, e.seat.tower())
		}
	}
	return newTowerHall(e)
}

// towerHall är salen: alla torn som finns just nu.
type towerHall struct {
	env      *env
	hall     ormtornet.Hall
	loaded   bool
	selected int
	busy     string // vad som pågår, tomt om inget
	message  string
	book     *pages
}

type (
	hallLoaded struct {
		owner *towerHall
		hall  ormtornet.Hall
		err   error
	}
	hallTick    struct{ owner *towerHall }
	towerOpened struct {
		owner *towerHall
		tower ormtornet.Tower
		err   error
	}
	bookLoaded struct {
		owner screen
		book  ormtornet.Book
		err   error
	}
)

func newTowerHall(e *env) *towerHall { return &towerHall{env: e} }

func (h *towerHall) title() string {
	if h.book != nil {
		return h.book.name
	}
	return "Ormtornet"
}

func (h *towerHall) position() Position {
	seat := h.env.seat
	seat.Inside = false
	return Position{Screen: "ormtornet", Tower: &seat}
}

func (h *towerHall) hints() string {
	if h.book != nil {
		return h.book.hints("salen")
	}
	return hintLine(hint("Enter", "kliv in"), hint("N", "nytt torn"), hint("B", "boken"), hint("Esc", "meny"))
}

func (h *towerHall) init() tea.Cmd { return h.load() }

// load hämtar listan. Behörigheten kontrolleras varje gång, så att en
// avstängd funktion gäller direkt.
func (h *towerHall) load() tea.Cmd {
	client := h.env.deps.Tower
	if err := h.env.deps.Core.TowerAccess(h.env.account.ID); err != nil || client == nil {
		return h.denied(err)
	}
	return func() tea.Msg {
		hall, err := client.Hall(context.Background())
		return hallLoaded{h, hall, err}
	}
}

func (h *towerHall) denied(err error) tea.Cmd {
	if err != nil {
		if _, cmd := fail(err); cmd != nil {
			return cmd
		}
	}
	return goTo(newMenu)
}

func (h *towerHall) update(msg tea.Msg) (screen, tea.Cmd) {
	e := h.env
	switch msg := msg.(type) {
	case hallLoaded:
		if msg.owner != h {
			return h, nil
		}
		if msg.err != nil {
			h.message = capitalizeFirst(msg.err.Error()) + "."
		} else {
			// Markeringen följer tornet och inte platsen i listan.
			code := e.seat.Code
			if h.loaded && h.selected < len(h.hall.Towers) {
				code = h.hall.Towers[h.selected].Code
			}
			h.hall, h.loaded, h.message = msg.hall, true, ""
			h.selected = min(h.selected, max(len(h.hall.Towers)-1, 0))
			for i, t := range h.hall.Towers {
				if t.Code == code {
					h.selected = i
				}
			}
		}
		return h, tea.Tick(4*time.Second, func(time.Time) tea.Msg { return hallTick{h} })
	case hallTick:
		if msg.owner == h {
			return h, h.load()
		}
	case towerOpened:
		if msg.owner != h {
			return h, nil
		}
		h.busy = ""
		if msg.err != nil {
			h.message = capitalizeFirst(msg.err.Error()) + "."
			return h, nil
		}
		return h, h.enter(msg.tower)
	case bookLoaded:
		if msg.owner != screen(h) {
			return h, nil
		}
		h.busy = ""
		if msg.err != nil {
			h.message = capitalizeFirst(msg.err.Error()) + "."
		} else {
			h.book = bookPages(msg.book)
		}
	case hub.AccountChanged:
		if err := e.deps.Core.TowerAccess(e.account.ID); err != nil {
			return h, h.denied(err)
		}
	case tea.KeyPressMsg:
		return h, h.key(msg)
	}
	return h, nil
}

func (h *towerHall) key(msg tea.KeyPressMsg) tea.Cmd {
	e := h.env
	if h.book != nil {
		if k := msg.String(); k == "esc" || k == "q" || k == "b" {
			h.book = nil
		} else {
			h.book.update(msg, e.bodyHeight())
		}
		return nil
	}
	key := strings.ToLower(msg.String())
	if key == "esc" || key == "q" {
		return goTo(newMenu)
	}
	if h.busy != "" {
		return nil
	}
	switch key {
	case "up", "k":
		h.selected = max(h.selected-1, 0)
	case "down", "j":
		h.selected = min(h.selected+1, max(len(h.hall.Towers)-1, 0))
	case "enter":
		if h.selected >= len(h.hall.Towers) {
			return nil
		}
		t := h.hall.Towers[h.selected]
		switch {
		case t.Open || t.Code == e.seat.Code:
			return h.enter(t)
		case t.Phase == ormtornet.PhasePlay:
			h.message = "Där pågår en vandring. Vänta tills den är slut, eller starta ett eget torn med N."
		default:
			h.message = "Tornet är fullt."
		}
	case "n":
		if err := e.deps.Core.TowerAccess(e.account.ID); err != nil {
			return h.denied(err)
		}
		h.busy, h.message = "Tornet reser sig ur dimman ...", ""
		client := e.deps.Tower
		return func() tea.Msg {
			t, err := client.Open(context.Background())
			return towerOpened{h, t, err}
		}
	case "b":
		h.busy, h.message = "Bläddrar fram boken ...", ""
		var from ormtornet.Tower
		if h.selected < len(h.hall.Towers) {
			from = h.hall.Towers[h.selected]
		}
		return loadBook(e, h, from)
	}
	return nil
}

func loadBook(e *env, owner screen, from ormtornet.Tower) tea.Cmd {
	client := e.deps.Tower
	return func() tea.Msg {
		b, err := client.Book(context.Background(), from)
		return bookLoaded{owner, b, err}
	}
}

func (h *towerHall) enter(t ormtornet.Tower) tea.Cmd {
	if err := h.env.deps.Core.TowerAccess(h.env.account.ID); err != nil {
		return h.denied(err)
	}
	return goTo(func(e *env) *towerPlay { return enterTower(e, t) })
}

func (h *towerHall) view() string {
	e := h.env
	if h.book != nil {
		return h.book.view(e.width, e.bodyHeight())
	}
	var foot []string
	if h.busy != "" {
		foot = append(foot, styleDim.Render(h.busy))
	}
	if h.message != "" {
		foot = append(foot, styleError.Render(wrap(h.message, e.width)))
	}
	head := []string{wrap(styleDim.Render("Mitt i tornet sägs en orm sova kring en skatt. Ta så mycket du vågar och gå ut innan solen går ner."), e.width), ""}
	var list []string
	switch {
	case !h.loaded && h.message == "":
		list = []string{styleDim.Render("Ser efter vilka torn som står i dimman ...")}
	case h.loaded && len(h.hall.Towers) == 0:
		list = []string{styleDim.Render("Inga torn står i dimman just nu. Tryck N och res det första.")}
	}
	used := 0
	for _, s := range append(head, foot...) {
		used += strings.Count(s, "\n") + 1
	}
	start, end := window(len(h.hall.Towers), h.selected, max(e.bodyHeight()-used-3, 1))
	for i := start; i < end; i++ {
		t := h.hall.Towers[i]
		name, mark := string(t.Name), "  "
		if i == h.selected {
			name, mark = styleBold.Render(name), styleKey.Render("› ")
		}
		line := mark + name + "  " + hallPhase(t) + styleDim.Render(fmt.Sprintf("  %d vandrare", t.Humans))
		if t.AI > 0 {
			line += styleDim.Render(fmt.Sprintf(", %d AI", t.AI))
		}
		if t.Code == e.seat.Code {
			line += styleAccent.Render("  du vandrade här")
		}
		list = append(list, line)
	}
	if h.selected < len(h.hall.Towers) {
		var names []string
		for _, p := range h.hall.Towers[h.selected].People {
			names = append(names, string(p.Name))
		}
		if len(names) > 0 {
			list = append(list, "", styleDim.Render("Där är: ")+strings.Join(names, ", "))
		}
	}
	if len(foot) > 0 {
		foot = append([]string{""}, foot...)
	}
	return strings.Join(append(append(head, list...), foot...), "\n")
}

func hallPhase(t ormtornet.Tower) string {
	switch {
	case t.Phase == ormtornet.PhasePlay:
		return styleDim.Render(fmt.Sprintf("vandrar, runda %d", t.Round))
	case t.Phase == ormtornet.PhaseEnd:
		return styleGood.Render("vid slutet")
	case t.StartsIn > 0:
		return styleGood.Render(fmt.Sprintf("börjar om %d s", t.StartsIn))
	}
	return styleGood.Render("väntar")
}
