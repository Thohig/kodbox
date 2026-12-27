// Package edit är den gemensamma editorn: ett dokument som flera
// sessioner redigerar samtidigt, var och en med sin egen markör.
//
// Alla sessioner körs i samma program, så dokumentet finns på ett enda
// ställe. Ändringarna görs en i taget under ett lås, i den ordning de
// kommer in, och de andras markörer flyttas med. Det behövs därför ingen
// sammanslagning av olika kopior.
package edit

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// MaxSize är den största text som går att redigera, i tecken.
const MaxSize = 1 << 20

var ErrTooLarge = errors.New("filen blir för stor")

// Pos är en plats i texten: rad och tecken på raden, båda från noll.
type Pos struct{ Line, Col int }

func (p Pos) before(q Pos) bool { return p.Line < q.Line || p.Line == q.Line && p.Col < q.Col }

// Cursor är en deltagares markör, så som de andra ser den.
type Cursor struct {
	Session   int64
	AccountID int64
	Name      string
	Color     int // ordningsnummer bland deltagarna, för att välja färg
	Pos       Pos
}

type participant struct {
	Cursor
	wake    func()      // säger till sessionen att dokumentet har ändrats
	pending atomic.Bool // en påminnelse är redan på väg
	wantCol int         // kolumnen markören siktar på vid upp och ner
}

// Doc är texten och markörerna.
type Doc struct {
	mu      sync.Mutex
	lines   [][]rune
	size    int // antal tecken, radbrytningar inräknade
	version int64
	parts   map[int64]*participant
	colors  int
	editors map[string]bool // de som har ändrat något sedan senast sparat

	cacheVersion int64
	cache        []string
}

// NewDoc ger ett dokument med texten. Radbrytningar ska vara \n.
func NewDoc(text string) *Doc {
	d := &Doc{parts: map[int64]*participant{}, editors: map[string]bool{}, cacheVersion: -1}
	d.setText(text)
	return d
}

func (d *Doc) setText(text string) {
	d.lines = d.lines[:0]
	for _, line := range strings.Split(text, "\n") {
		d.lines = append(d.lines, []rune(line))
	}
	d.size = len([]rune(text))
}

// Text är hela dokumentet.
func (d *Doc) Text() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.text()
}

func (d *Doc) text() string {
	var b strings.Builder
	b.Grow(d.size)
	for i, line := range d.lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(string(line))
	}
	return b.String()
}

// Version ökar med ett för varje ändring av texten.
func (d *Doc) Version() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.version
}

// Join lägger till en deltagare med markören i början. wake anropas,
// utan att dokumentet väntar på den, när någon annan har ändrat något.
func (d *Doc) Join(session, accountID int64, name string, wake func()) {
	d.mu.Lock()
	p := &participant{Cursor: Cursor{Session: session, AccountID: accountID, Name: name, Color: d.colors}, wake: wake}
	d.colors++
	d.parts[session] = p
	d.mu.Unlock()
	d.notify(session)
}

// Leave tar bort deltagaren. Svaret är hur många som är kvar.
func (d *Doc) Leave(session int64) int {
	d.mu.Lock()
	delete(d.parts, session)
	left := len(d.parts)
	d.mu.Unlock()
	d.notify(session)
	return left
}

// Seen ska anropas när sessionen har ritat om efter en påminnelse.
func (d *Doc) Seen(session int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p := d.parts[session]; p != nil {
		p.pending.Store(false)
	}
}

// notify påminner alla utom avsändaren. En deltagare som redan har en
// påminnelse på väg får ingen ny, så en långsam session samlar inte på
// sig en kö.
func (d *Doc) notify(from int64) {
	d.mu.Lock()
	var wake []func()
	for id, p := range d.parts {
		if id != from && p.wake != nil && p.pending.CompareAndSwap(false, true) {
			wake = append(wake, p.wake)
		}
	}
	d.mu.Unlock()
	for _, w := range wake {
		w()
	}
}

// clamp håller en plats inom texten.
func (d *Doc) clamp(p Pos) Pos {
	p.Line = min(max(p.Line, 0), len(d.lines)-1)
	p.Col = min(max(p.Col, 0), len(d.lines[p.Line]))
	return p
}

// Insert skriver text vid deltagarens markör. Texten får innehålla
// radbrytningar.
func (d *Doc) Insert(session int64, text string) error {
	if text == "" {
		return nil
	}
	d.mu.Lock()
	p := d.parts[session]
	if p == nil {
		d.mu.Unlock()
		return nil
	}
	added := []rune(text)
	if d.size+len(added) > MaxSize {
		d.mu.Unlock()
		return ErrTooLarge
	}
	at := d.clamp(p.Pos)
	pieces := strings.Split(text, "\n")
	line := d.lines[at.Line]
	head, tail := line[:at.Col:at.Col], append([]rune(nil), line[at.Col:]...)

	fresh := make([][]rune, len(pieces))
	for i, piece := range pieces {
		fresh[i] = []rune(piece)
	}
	fresh[0] = append(head, fresh[0]...)
	lastLen := len(fresh[len(fresh)-1])
	fresh[len(fresh)-1] = append(fresh[len(fresh)-1], tail...)
	d.lines = append(d.lines[:at.Line], append(fresh, d.lines[at.Line+1:]...)...)

	end := Pos{at.Line + len(pieces) - 1, lastLen}
	for _, other := range d.parts {
		c := d.clampLoose(other.Pos)
		// En annan markör på exakt samma plats står kvar före den nya
		// texten. Annars skulle dess nästa backsteg ta bort det någon
		// annan just skrev.
		if c.before(at) || c == at {
			continue
		}
		if c.Line == at.Line {
			c.Col = end.Col + (c.Col - at.Col)
		}
		c.Line += len(pieces) - 1
		other.Pos = c
	}
	p.Pos, p.wantCol = end, -1
	d.changed(p, len(added))
	d.mu.Unlock()
	d.notify(session)
	return nil
}

// clampLoose är som clamp men för markörer som ska räknas om mot en
// text som just har ändrats: bara negativa värden rättas.
func (d *Doc) clampLoose(p Pos) Pos {
	return Pos{max(p.Line, 0), max(p.Col, 0)}
}

func (d *Doc) changed(p *participant, delta int) {
	d.size += delta
	d.version++
	d.editors[p.Name] = true
}

// remove tar bort texten mellan a och b och flyttar markörerna.
func (d *Doc) remove(p *participant, a, b Pos) {
	if !a.before(b) {
		return
	}
	removed := 0
	if a.Line == b.Line {
		removed = b.Col - a.Col
	} else {
		removed = len(d.lines[a.Line]) - a.Col + b.Col + (b.Line - a.Line)
		for i := a.Line + 1; i < b.Line; i++ {
			removed += len(d.lines[i])
		}
	}
	joined := append(append([]rune(nil), d.lines[a.Line][:a.Col]...), d.lines[b.Line][b.Col:]...)
	d.lines = append(d.lines[:a.Line], append([][]rune{joined}, d.lines[b.Line+1:]...)...)
	for _, other := range d.parts {
		c := other.Pos
		switch {
		case !a.before(c): // före eller vid början: står kvar
		case c.before(b):
			c = a
		case c.Line == b.Line:
			c = Pos{a.Line, a.Col + (c.Col - b.Col)}
		default:
			c.Line -= b.Line - a.Line
		}
		other.Pos = c
	}
	p.Pos, p.wantCol = a, -1
	d.changed(p, -removed)
}

// Backspace tar bort tecknet före markören, eller radbrytningen.
func (d *Doc) Backspace(session int64) { d.erase(session, -1) }

// Delete tar bort tecknet vid markören, eller radbrytningen.
func (d *Doc) Delete(session int64) { d.erase(session, 1) }

func (d *Doc) erase(session int64, direction int) {
	d.mu.Lock()
	p := d.parts[session]
	if p == nil {
		d.mu.Unlock()
		return
	}
	at := d.clamp(p.Pos)
	a, b := at, at
	if direction < 0 {
		a = d.step(at, -1)
	} else {
		b = d.step(at, 1)
	}
	before := d.version
	d.remove(p, a, b)
	changed := d.version != before
	d.mu.Unlock()
	if changed {
		d.notify(session)
	}
}

// DeleteLine tar bort hela raden som markören står på.
func (d *Doc) DeleteLine(session int64) {
	d.mu.Lock()
	p := d.parts[session]
	if p == nil {
		d.mu.Unlock()
		return
	}
	at := d.clamp(p.Pos)
	a, b := Pos{at.Line, 0}, Pos{at.Line + 1, 0}
	if at.Line == len(d.lines)-1 {
		b = Pos{at.Line, len(d.lines[at.Line])}
		if at.Line > 0 {
			a = Pos{at.Line - 1, len(d.lines[at.Line-1])}
		}
	}
	before := d.version
	d.remove(p, a, b)
	if at.Line < len(d.lines) {
		p.Pos = Pos{min(at.Line, len(d.lines)-1), 0}
	}
	changed := d.version != before
	d.mu.Unlock()
	if changed {
		d.notify(session)
	}
}

// step ger platsen ett tecken framåt eller bakåt, över radgränser.
func (d *Doc) step(p Pos, direction int) Pos {
	switch {
	case direction < 0 && p.Col > 0:
		p.Col--
	case direction < 0 && p.Line > 0:
		p.Line--
		p.Col = len(d.lines[p.Line])
	case direction > 0 && p.Col < len(d.lines[p.Line]):
		p.Col++
	case direction > 0 && p.Line < len(d.lines)-1:
		p.Line, p.Col = p.Line+1, 0
	}
	return p
}

// Move är en förflyttning av markören.
type Move int

const (
	Left Move = iota
	Right
	Up
	Down
	Home
	End
	Top
	Bottom
)

// MoveCursor flyttar deltagarens markör. lines är hur många rader upp
// eller ner (för Up och Down), annars oviktigt.
func (d *Doc) MoveCursor(session int64, move Move, lines int) {
	d.mu.Lock()
	p := d.parts[session]
	if p == nil {
		d.mu.Unlock()
		return
	}
	at := d.clamp(p.Pos)
	want := p.wantCol
	if want < 0 {
		want = at.Col
	}
	switch move {
	case Left:
		at, want = d.step(at, -1), -1
	case Right:
		at, want = d.step(at, 1), -1
	case Up, Down:
		if move == Up {
			lines = -lines
		}
		at.Line = min(max(at.Line+lines, 0), len(d.lines)-1)
		at.Col = min(want, len(d.lines[at.Line]))
	case Home:
		at.Col, want = 0, -1
	case End:
		at.Col, want = len(d.lines[at.Line]), -1
	case Top:
		at, want = Pos{}, -1
	case Bottom:
		at.Line = len(d.lines) - 1
		at.Col, want = len(d.lines[at.Line]), -1
	}
	moved := at != p.Pos
	p.Pos, p.wantCol = at, want
	d.mu.Unlock()
	if moved {
		d.notify(session)
	}
}

// SetCursor ställer markören på en plats, till exempel efter en omstart.
func (d *Doc) SetCursor(session int64, pos Pos) {
	d.mu.Lock()
	if p := d.parts[session]; p != nil {
		p.Pos, p.wantCol = d.clamp(pos), -1
	}
	d.mu.Unlock()
	d.notify(session)
}

// View är det en session behöver för att rita dokumentet.
type View struct {
	Lines   []string // raderna från From
	From    int
	Total   int      // antal rader i hela dokumentet
	Cursors []Cursor // alla deltagares markörer, den egna först
	Version int64
}

// View ger raderna from till from+count och alla markörer.
func (d *Doc) View(session int64, from, count int) View {
	d.mu.Lock()
	defer d.mu.Unlock()
	from = min(max(from, 0), len(d.lines))
	to := min(from+max(count, 0), len(d.lines))
	v := View{From: from, Total: len(d.lines), Version: d.version}
	for _, line := range d.lines[from:to] {
		v.Lines = append(v.Lines, string(line))
	}
	for _, p := range d.parts {
		c := p.Cursor
		c.Pos = d.clamp(c.Pos)
		v.Cursors = append(v.Cursors, c)
	}
	sort.Slice(v.Cursors, func(i, j int) bool {
		a, b := v.Cursors[i], v.Cursors[j]
		if (a.Session == session) != (b.Session == session) {
			return a.Session == session
		}
		return a.Color < b.Color
	})
	return v
}

// Rendered ger hela dokumentet som färdiga rader, till exempel med
// färgad syntax. render körs högst en gång per version av texten, hur
// många som än tittar.
func (d *Doc) Rendered(render func(text string) []string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cacheVersion != d.version {
		d.cache, d.cacheVersion = render(d.text()), d.version
	}
	return d.cache
}

// Editors är namnen på dem som har ändrat något sedan senast sparat.
func (d *Doc) Editors() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	names := make([]string, 0, len(d.editors))
	for name := range d.editors {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (d *Doc) addEditors(names []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, name := range names {
		d.editors[name] = true
	}
}

// Saved nollställer listan över dem som har ändrat något.
func (d *Doc) Saved() {
	d.mu.Lock()
	d.editors = map[string]bool{}
	d.mu.Unlock()
	d.notify(0)
}

// Replace byter hela texten, till exempel när ändringarna slängs. Alla
// markörer hålls inom den nya texten.
func (d *Doc) Replace(text string) {
	d.mu.Lock()
	d.setText(text)
	d.version++
	d.editors = map[string]bool{}
	for _, p := range d.parts {
		p.Pos, p.wantCol = d.clamp(p.Pos), -1
	}
	d.mu.Unlock()
	d.notify(0)
}
