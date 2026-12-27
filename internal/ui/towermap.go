package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/ormtornet"
)

// Kartan över Ormtornet. Varje rum är tre tecken brett och ett högt, med
// murar runt som grannrummen delar:
//
//	┌───┬───┐
//	║ @    k│
//	└───┴╴ ╶┘
//
// En lucka i muren är en dörr, och den dubbla linjen en port ut.

// wall är vad som finns i en kant mellan två rum. Säger rummen olika
// gäller det högsta: en dörr man känner till är en dörr.
type wall int

const (
	noWall wall = iota
	stone
	doorway
	gateShut
	gateOpen
)

type mapCell struct {
	r     rune
	style *lipgloss.Style
}

// junctions är hörnen, efter vilka av kanterna uppåt, höger, nedåt och
// vänster (1, 2, 4, 8) som finns.
var junctions = []rune(" ╵╶└╷│┌├╴┘─┴┐┤┬┼")

// towerMap ritar det vandraren känner till, som ett fönster på högst
// width × height tecken runt vandraren när tornet inte ryms.
func towerMap(st ormtornet.State, width, height int) []string {
	if me, ok := st.Me(); ok {
		return towerMapAt(st, width, height, me.X, me.Y)
	}
	return towerMapAt(st, width, height, -1, -1)
}

// towerMapAt ritar kartan med rummet (atX, atY) i mitten av fönstret, eller
// tornets mitt när det rummet inte finns.
func towerMapAt(st ormtornet.State, width, height, atX, atY int) []string {
	n := st.Size
	w, h := 4*n+1, 2*n+1
	cells := make([][]mapCell, h)
	for y := range cells {
		cells[y] = make([]mapCell, w)
		for x := range cells[y] {
			cells[y][x] = mapCell{' ', &styleDim}
		}
	}
	across := make([][]wall, n+1) // kanten ovanför rum (x, y)
	along := make([][]wall, n)    // kanten till vänster om rum (x, y)
	for y := range across {
		across[y] = make([]wall, n)
	}
	for y := range along {
		along[y] = make([]wall, n+1)
	}
	inside := func(x, y int) bool { return x >= 0 && y >= 0 && x < n && y < n }
	put := func(x, y, slot int, r rune, style *lipgloss.Style) {
		cells[2*y+1][4*x+1+slot] = mapCell{r, style}
	}

	for _, r := range st.Rooms {
		if !inside(r.X, r.Y) {
			continue
		}
		edges := [4]*wall{&across[r.Y][r.X], &along[r.Y][r.X+1], &across[r.Y+1][r.X], &along[r.Y][r.X]}
		for d, edge := range edges {
			kind := stone
			switch {
			case r.Exit == d && r.Shut:
				kind = gateShut
			case r.Exit == d:
				kind = gateOpen
			case r.Doors[d]:
				kind = doorway
			}
			*edge = max(*edge, kind)
		}
		if r.Collapsed {
			for slot := range 3 {
				put(r.X, r.Y, slot, '▒', &styleDim)
			}
			continue
		}
		switch {
		case r.Chamber():
			put(r.X, r.Y, 2, '$', &styleKey)
		case r.Chest:
			put(r.X, r.Y, 2, '=', &styleKey)
		case r.Bowl:
			put(r.X, r.Y, 2, 'u', &styleKey)
		case r.Hide == "ditt":
			put(r.X, r.Y, 2, '*', &styleKey)
		case r.Mark != "":
			put(r.X, r.Y, 2, 'x', &styleDim)
		}
	}
	for _, m := range st.Monsters {
		if inside(m.X, m.Y) {
			put(m.X, m.Y, 0, glyph(m.Glyph), &styleError)
		}
	}
	centerX, centerY := w/2, h/2
	if inside(atX, atY) {
		centerX, centerY = 4*atX+2, 2*atY+1
	}
	me, here := st.Me()
	for _, p := range st.Players {
		if p.ID != st.You && !p.Hidden && p.Status != ormtornet.StatusOut && inside(p.X, p.Y) {
			// Ryms inte alla i rummet nämner panelen dem ändå.
			for slot := range 3 {
				if slot == 1 && here && p.X == me.X && p.Y == me.Y {
					continue // där står man själv
				}
				if at := cells[2*p.Y+1][4*p.X+1+slot]; at.r == ' ' {
					put(p.X, p.Y, slot, rune('1'+p.Slot%9), &styleTitle)
					break
				}
			}
		}
	}
	if here && inside(me.X, me.Y) {
		put(me.X, me.Y, 1, '@', &styleAccent)
	}

	for y := range across {
		for x, kind := range across[y] {
			var text string
			style := &styleDim
			switch kind {
			case noWall:
				continue
			case stone:
				text = "───"
			case doorway:
				text = "╴ ╶"
			case gateShut:
				text = "▒▒▒"
			case gateOpen:
				text, style = "═══", &styleGood
			}
			for i, r := range []rune(text) {
				cells[2*y][4*x+1+i] = mapCell{r, style}
			}
		}
	}
	for y := range along {
		for x, kind := range along[y] {
			if kind == noWall {
				continue
			}
			cell := mapCell{'│', &styleDim}
			switch kind {
			case doorway:
				cell.r = ' '
			case gateShut:
				cell.r = '▒'
			case gateOpen:
				cell = mapCell{'║', &styleGood}
			}
			cells[2*y+1][4*x] = cell
		}
	}
	for y := 0; y <= n; y++ {
		for x := 0; x <= n; x++ {
			bits := 0
			if y > 0 && along[y-1][x] != noWall {
				bits |= 1
			}
			if x < n && across[y][x] != noWall {
				bits |= 2
			}
			if y < n && along[y][x] != noWall {
				bits |= 4
			}
			if x > 0 && across[y][x-1] != noWall {
				bits |= 8
			}
			cells[2*y][4*x] = mapCell{junctions[bits], &styleDim}
		}
	}

	left, right := around(w, centerX, width)
	top, bottom := around(h, centerY, height)
	lines := make([]string, 0, bottom-top)
	for _, row := range cells[top:bottom] {
		lines = append(lines, drawCells(row[left:right]))
	}
	return lines
}

// around ger det stycke av n som visas runt mitten när size ryms.
func around(n, middle, size int) (from, to int) {
	size = min(max(size, 1), n)
	from = min(max(middle-size/2, 0), n-size)
	return from, from + size
}

// drawCells ritar en rad med ett färgbyte bara där färgen ändras.
func drawCells(row []mapCell) string {
	var b strings.Builder
	for i := 0; i < len(row); {
		j := i
		var run strings.Builder
		for ; j < len(row) && row[j].style == row[i].style; j++ {
			run.WriteRune(row[j].r)
		}
		b.WriteString(row[i].style.Render(run.String()))
		i = j
	}
	return b.String()
}

// glyph är varelsens tecken om det är ett tecken brett, annars ett
// utropstecken, så att kartan aldrig förskjuts.
func glyph(t ormtornet.Text) rune {
	if r := []rune(string(t)); len(r) == 1 && ansi.StringWidth(string(t)) == 1 {
		return r[0]
	}
	return '!'
}
