package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"kodbox/internal/ormtornet"
)

// replayPace är hur länge varje runda visas i reprisen. Webben har 0,65
// sekunder; här ska man också hinna läsa vad som hände.
const replayPace = 1200 * time.Millisecond

// towerReplay är vandringen igen, runda för runda: kartan med alla
// vandrare, deras guld och det som hände.
type towerReplay struct {
	data    ormtornet.Replay
	events  [][]string // vad som hände, för varje bild
	me      int        // den egna platsen i data.People, -1 om man inte var med
	follow  int        // den som kartan följer
	at      int
	playing bool
	ticking bool // nästa bild är på väg
}

func newTowerReplay(st ormtornet.State) *towerReplay {
	r := &towerReplay{data: *st.Replay, me: -1}
	r.events = make([][]string, len(r.data.Frames))
	if me, ok := st.Me(); ok {
		for i, p := range r.data.People {
			if p.Name == me.Name {
				r.me, r.follow = i, i
			}
		}
	}
	last := len(r.data.Frames) - 1
	for _, round := range r.data.Wakes {
		if round >= 0 && round <= last {
			r.events[round] = append(r.events[round], styleError.Render("Ormen vaknar."))
		}
	}
	for _, book := range st.Books {
		add := func(round int, text string) {
			if round > 0 && text != "" {
				round = min(round, last)
				r.events[round] = append(r.events[round], styleBold.Render(string(book.Name))+": "+text)
			}
		}
		for _, part := range book.Parts {
			if part.Card != nil {
				add(part.Round, string(part.Card.Title))
			}
		}
		for _, g := range book.Gold {
			add(g.Round, fmt.Sprintf("%s (%+d guld)", g.Text, g.Amount))
		}
	}
	return r
}

// open spelar reprisen när man kommer till fliken, om den inte är sedd.
func (r *towerReplay) open() { r.playing = r.at < len(r.data.Frames)-1 }

func (r *towerReplay) advance() {
	if !r.playing {
		return
	}
	r.show(r.at + 1)
	r.playing = r.at < len(r.data.Frames)-1
}

func (r *towerReplay) show(at int) { r.at = min(max(at, 0), len(r.data.Frames)-1) }

func (r *towerReplay) update(key tea.KeyPressMsg) bool {
	last := len(r.data.Frames) - 1
	step := func(at int) { r.playing = false; r.show(at) }
	switch key.String() {
	case "space":
		if !r.playing && r.at == last {
			r.at = 0
		}
		r.playing = !r.playing && last > 0
	case "up", "k":
		step(r.at - 1)
	case "down", "j":
		step(r.at + 1)
	case "pgup":
		step(r.at - 10)
	case "pgdown":
		step(r.at + 10)
	case "home", "g":
		step(0)
	case "end", "G":
		step(last)
	case "f":
		r.follow = (r.follow + 1) % len(r.data.People)
	default:
		return false
	}
	return true
}

func (r *towerReplay) hints() []string {
	play := "spela"
	if r.playing {
		play = "paus"
	}
	return []string{hint("Mellanslag", play), hint("↑↓", "runda"), hint("F", "följ nästa")}
}

// state är läget i den runda som visas, så att kartan ritas som annars.
func (r *towerReplay) state() ormtornet.State {
	st := ormtornet.State{You: r.me + 1, Size: r.data.Size, Rooms: slices.Clone(r.data.Rooms)}
	if len(r.data.Chambers) > 0 {
		// Kammaren flyttar när ormen vaknar; rummen säger var den slutade.
		now := r.data.Chambers[0]
		for _, c := range r.data.Chambers {
			if c.From <= r.at {
				now = c
			}
		}
		for i := range st.Rooms {
			room := &st.Rooms[i]
			switch at := room.X == now.X && room.Y == now.Y; {
			case at:
				room.Kind = "kammare"
			case room.Chamber():
				room.Kind = "rum"
			}
		}
	}
	for i, s := range r.data.Frames[r.at] {
		st.Players = append(st.Players, ormtornet.Player{ID: i + 1, Name: r.data.People[i].Name, Slot: r.data.People[i].Slot,
			X: s.X, Y: s.Y, Status: s.Status, Hidden: s.Cellar})
	}
	return st
}

func (r *towerReplay) view(width, rows int) []string {
	last := len(r.data.Frames) - 1
	head := fmt.Sprintf("Runda %d av %d", r.at, last)
	switch r.at {
	case last:
		head = "Slutet"
	case 0:
		head = "Före vandringen"
	}
	const bar = 20
	full := bar
	if last > 0 {
		full = r.at * bar / last
	}
	line := styleKey.Render(strings.Repeat("━", full)) + styleDim.Render(strings.Repeat("─", bar-full)) + " " + styleTitle.Render(head)
	if !r.playing && width >= 50 {
		line += styleDim.Render("  pausad")
	}
	rows--

	frame := r.data.Frames[r.at]
	st := r.state()
	panel := func(width int) []string {
		var out []string
		add := func(text string) { out = append(out, strings.Split(wrap(text, width), "\n")...) }
		for i, p := range r.data.People {
			mark, name := styleTitle.Render(fmt.Sprint(p.Slot%9+1)), string(p.Name)
			if i == r.me {
				mark, name = styleAccent.Render("@"), styleAccent.Render(name)
			}
			s := frame[i]
			text := mark + " " + name + fmt.Sprintf(" %d guld", s.Gold)
			switch {
			case s.Status == ormtornet.StatusOut:
				text += styleGood.Render(" · ute")
			case s.Status == ormtornet.StatusDead:
				text += styleError.Render(" · död")
			case s.Status == ormtornet.StatusLost:
				text += styleError.Render(" · kvar i mörkret")
			case s.Cellar:
				text += styleDim.Render(" · i valven")
			}
			if i == r.follow {
				text += styleDim.Render(" ‹")
			}
			add(text)
		}
		if len(r.events[r.at]) > 0 {
			add("")
			for _, e := range r.events[r.at] {
				add("· " + e)
			}
		}
		return out
	}
	x, y := frame[r.follow].X, frame[r.follow].Y
	if width < 64 {
		half := max(rows/2, 3)
		body := towerMapAt(st, width, half, x, y)
		body = append(body, panel(width)...)
		return append([]string{line}, body[:min(len(body), max(rows, 1))]...)
	}
	mapWidth := min(4*st.Size+1, width-32)
	left := towerMapAt(st, mapWidth, rows, x, y)
	right := panel(width - mapWidth - 3)
	body := lipgloss.JoinHorizontal(lipgloss.Top,
		lipgloss.NewStyle().Width(mapWidth+3).Render(strings.Join(left, "\n")),
		strings.Join(right[:min(len(right), max(rows, 1))], "\n"))
	return append([]string{line}, strings.Split(body, "\n")...)
}
