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

	undo, redo stack
	doing      kind // det pågående steget att ångra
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

	checked        bool // problems är syntaxfelen i checkedVersion
	checkedVersion int64
	problems       []Problem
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

// edit gör en ändring åt en deltagare och påminner de andra om texten
// ändrades.
func (d *Doc) edit(session int64, change func(p *participant) error) error {
	d.mu.Lock()
	p := d.parts[session]
	if p == nil {
		d.mu.Unlock()
		return nil
	}
	p.Pos = d.clamp(p.Pos)
	before := d.version
	err := change(p)
	p.undo = p.undo.trim()
	changed := d.version != before
	d.mu.Unlock()
	if changed {
		d.notify(session)
	}
	return err
}

// Insert skriver text vid deltagarens markör. Texten får innehålla
// radbrytningar.
func (d *Doc) Insert(session int64, text string) error {
	return d.edit(session, func(p *participant) error { return d.write(p, []rune(text)) })
}

// write skriver text vid markören och flyttar den till slutet av texten.
func (d *Doc) write(p *participant, text []rune) error {
	if len(text) == 0 {
		return nil
	}
	if d.size+len(text) > MaxSize {
		return ErrTooLarge
	}
	k := kindNone
	if len(text) == 1 && text[0] != '\n' {
		k = kindTyping
		// Varje ord är ett eget steg att ångra.
		if line := d.lines[p.Pos.Line]; p.Pos.Col > 0 && line[p.Pos.Col-1] == ' ' && text[0] != ' ' {
			p.doing = kindNone
		}
	}
	p.begin(k)
	d.put(p, p.Pos, text)
	return nil
}

// put skriver text på en plats inom det pågående steget, med markören
// efter texten.
func (d *Doc) put(p *participant, at Pos, text []rune) {
	inverse, end := d.insertAt(p, at, d.offset(at), text)
	p.record(inverse)
	p.Pos, p.wantCol = end, -1
}

// cut tar bort texten mellan a och b inom det pågående steget, med
// markören där texten fanns.
func (d *Doc) cut(p *participant, a, b Pos) {
	if a.before(b) {
		p.record(d.removeRange(p, a, b, d.offset(a)))
		p.Pos, p.wantCol = a, -1
	}
}

// offset är platsen räknad i tecken från början av dokumentet.
func (d *Doc) offset(p Pos) int {
	n := p.Col
	for _, line := range d.lines[:p.Line] {
		n += len(line) + 1
	}
	return n
}

// posAt är motsatsen till offset.
func (d *Doc) posAt(offset int) Pos {
	for i, line := range d.lines {
		if offset <= len(line) {
			return Pos{i, offset}
		}
		offset -= len(line) + 1
	}
	return Pos{len(d.lines) - 1, len(d.lines[len(d.lines)-1])}
}

// insertAt skriver text på en plats, som också ges som offset. Alla
// markörer efter platsen flyttas med. Svaret är hur ändringen tas
// tillbaka och var texten slutar.
func (d *Doc) insertAt(p *participant, at Pos, offset int, text []rune) (inverse op, end Pos) {
	line := d.lines[at.Line]
	var fresh [][]rune
	from := 0
	for i, r := range text {
		if r == '\n' {
			fresh = append(fresh, append([]rune(nil), text[from:i]...))
			from = i + 1
		}
	}
	fresh = append(fresh, append([]rune(nil), text[from:]...))
	breaks := len(fresh) - 1
	fresh[0] = append(append(make([]rune, 0, len(line)+len(fresh[0])), line[:at.Col]...), fresh[0]...)
	end = Pos{at.Line + breaks, len(fresh[breaks])}
	fresh[breaks] = append(fresh[breaks], line[at.Col:]...)
	if breaks == 0 {
		d.lines[at.Line] = fresh[0]
	} else {
		d.lines = append(d.lines[:at.Line], append(fresh, d.lines[at.Line+1:]...)...)
	}

	for _, other := range d.parts {
		c := other.Pos
		// En annan markör på exakt samma plats står kvar före den nya
		// texten. Annars skulle dess nästa backsteg ta bort det någon
		// annan just skrev.
		if c.before(at) || c == at {
			continue
		}
		if c.Line == at.Line {
			c.Col = end.Col + (c.Col - at.Col)
		}
		c.Line += breaks
		other.Pos = c
	}
	d.changed(p, len(text), op{pos: offset, ins: text})
	return op{pos: offset, del: len(text)}, end
}

// changed räknar upp versionen, och räknar om det de andra kan ångra.
func (d *Doc) changed(p *participant, delta int, o op) {
	d.size += delta
	d.version++
	d.editors[p.Name] = true
	for _, other := range d.parts {
		if other != p {
			other.undo.rebase(o)
			other.redo.rebase(o)
		}
	}
}

// removeRange tar bort texten mellan a och b och flyttar markörerna.
// offset är platsen a. Svaret är hur ändringen tas tillbaka.
func (d *Doc) removeRange(p *participant, a, b Pos, offset int) (inverse op) {
	var removed []rune
	if a.Line == b.Line {
		line := d.lines[a.Line]
		removed = append(removed, line[a.Col:b.Col]...)
		d.lines[a.Line] = append(append(make([]rune, 0, len(line)), line[:a.Col]...), line[b.Col:]...)
	} else {
		removed = append(removed, d.lines[a.Line][a.Col:]...)
		for i := a.Line + 1; i < b.Line; i++ {
			removed = append(append(removed, '\n'), d.lines[i]...)
		}
		removed = append(append(removed, '\n'), d.lines[b.Line][:b.Col]...)
		joined := append(append([]rune(nil), d.lines[a.Line][:a.Col]...), d.lines[b.Line][b.Col:]...)
		d.lines = append(d.lines[:a.Line], append([][]rune{joined}, d.lines[b.Line+1:]...)...)
	}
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
	d.changed(p, -len(removed), op{pos: offset, del: len(removed)})
	return op{pos: offset, ins: removed}
}

// Backspace tar bort tecknet före markören, eller radbrytningen.
func (d *Doc) Backspace(session int64) { d.erase(session, -1) }

// Delete tar bort tecknet vid markören, eller radbrytningen.
func (d *Doc) Delete(session int64) { d.erase(session, 1) }

func (d *Doc) erase(session int64, direction int) {
	d.edit(session, func(p *participant) error {
		a, b := p.Pos, p.Pos
		if direction < 0 {
			a = d.step(a, -1)
		} else {
			b = d.step(b, 1)
		}
		if a.before(b) {
			p.begin(kindErasing)
			d.cut(p, a, b)
		}
		return nil
	})
}

// DeleteLine tar bort hela raden som markören står på.
func (d *Doc) DeleteLine(session int64) {
	d.edit(session, func(p *participant) error {
		at := p.Pos
		a, b := Pos{at.Line, 0}, Pos{at.Line + 1, 0}
		if at.Line == len(d.lines)-1 {
			b = Pos{at.Line, len(d.lines[at.Line])}
			if at.Line > 0 {
				a = Pos{at.Line - 1, len(d.lines[at.Line-1])}
			}
		}
		if a.before(b) {
			p.begin(kindNone)
			d.cut(p, a, b)
			p.Pos = Pos{min(at.Line, len(d.lines)-1), 0}
		}
		return nil
	})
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
	p.Pos, p.wantCol, p.doing = at, want, kindNone
	d.mu.Unlock()
	if moved {
		d.notify(session)
	}
}

// SetCursor ställer markören på en plats, till exempel efter en omstart.
func (d *Doc) SetCursor(session int64, pos Pos) {
	d.mu.Lock()
	if p := d.parts[session]; p != nil {
		p.Pos, p.wantCol, p.doing = d.clamp(pos), -1, kindNone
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
// markörer hålls inom den nya texten, och det går inte att ångra förbi
// bytet.
func (d *Doc) Replace(text string) {
	d.mu.Lock()
	d.setText(text)
	d.version++
	d.editors = map[string]bool{}
	for _, p := range d.parts {
		p.Pos, p.wantCol = d.clamp(p.Pos), -1
		p.undo, p.redo, p.doing = nil, nil, kindNone
	}
	d.mu.Unlock()
	d.notify(0)
}
