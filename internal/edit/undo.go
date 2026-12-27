package edit

// Ångra i ett dokument som flera skriver i samtidigt: var och en ångrar
// bara sina egna ändringar, och det de andra har skrivit står kvar.
//
// Varje deltagare har en stapel med det som ska göras för att ta
// tillbaka ändringarna, den senaste överst. När någon annan ändrar
// texten räknas stapeln om (rebase), så att den fortfarande stämmer med
// texten som den ser ut nu.

const (
	undoOps  = 1000        // delsteg som sparas per deltagare
	undoSize = 2 * MaxSize // tecken som sparas per deltagare
)

// op är en ändring på en plats, räknad i tecken från dokumentets
// början: antingen tas del tecken bort eller så skrivs ins dit.
type op struct {
	pos int
	del int
	ins []rune
}

func (o op) cost() int { return o.del + len(o.ins) }

// step är det som ångras med ett tryck. Det som ska göras först står
// sist i ops.
type step struct{ ops []op }

// stack är steg att ångra eller göra om, det som ska göras först sist.
type stack []step

func (s stack) top() *step { return &s[len(s)-1] }

// trim glömmer de äldsta stegen när stapeln blir för stor. Det senaste
// finns alltid kvar.
func (s stack) trim() stack {
	ops, size := 0, 0
	for i := len(s) - 1; i >= 0; i-- {
		ops += len(s[i].ops)
		for _, o := range s[i].ops {
			size += o.cost()
		}
		if i < len(s)-1 && (ops > undoOps || size > undoSize) {
			return append(stack(nil), s[i+1:]...)
		}
	}
	return s
}

// rebase räknar om stapeln efter att någon annan har gjort f.
func (s stack) rebase(f op) {
	fs := []op{f}
	for i := len(s) - 1; i >= 0; i-- {
		old := s[i].ops
		fresh := make([]op, 0, len(old))
		for j := len(old) - 1; j >= 0; j-- {
			var moved []op
			moved, fs = transform([]op{old[j]}, fs)
			fresh = append(fresh, moved...)
		}
		for a, b := 0, len(fresh)-1; a < b; a, b = a+1, b-1 {
			fresh[a], fresh[b] = fresh[b], fresh[a]
		}
		s[i].ops = fresh
		if len(fs) == 0 {
			return
		}
	}
}

// transform tar två följder av ändringar som utgår från samma text. as2
// är as så som de ska göras efter bs, och bs2 är bs efter as. Båda
// vägarna ger samma text.
func transform(as, bs []op) (as2, bs2 []op) {
	if len(as) == 1 && len(bs) == 1 {
		return cross(as[0], bs[0])
	}
	for _, a := range as {
		moved := []op{a}
		var rest []op
		for _, b := range bs {
			var b2 []op
			moved, b2 = transform(moved, []op{b})
			rest = append(rest, b2...)
		}
		as2, bs = append(as2, moved...), rest
	}
	return as2, bs
}

func cross(a, b op) (a2, b2 []op) {
	switch {
	case a.del == 0 && b.del == 0:
		if a.pos <= b.pos {
			b.pos += len(a.ins)
		} else {
			a.pos += len(b.ins)
		}
		return []op{a}, []op{b}
	case a.del == 0:
		return crossInsert(a, b)
	case b.del == 0:
		b2, a2 = crossInsert(b, a)
		return a2, b2
	}
	// Två borttagningar: det båda tar bort är redan borta för den andra.
	aEnd, bEnd := a.pos+a.del, b.pos+b.del
	both := max(min(aEnd, bEnd)-max(a.pos, b.pos), 0)
	x := op{pos: a.pos - max(min(bEnd, a.pos)-b.pos, 0), del: a.del - both}
	y := op{pos: b.pos - max(min(aEnd, b.pos)-a.pos, 0), del: b.del - both}
	if x.del > 0 {
		a2 = []op{x}
	}
	if y.del > 0 {
		b2 = []op{y}
	}
	return a2, b2
}

// crossInsert är cross för en ny text och en borttagning. Hamnar texten
// mitt i det som tas bort får den vara kvar, och borttagningen delas.
func crossInsert(ins, del op) (ins2, del2 []op) {
	n := len(ins.ins)
	switch {
	case ins.pos <= del.pos:
		del.pos += n
	case ins.pos >= del.pos+del.del:
		ins.pos -= del.del
	default:
		before := ins.pos - del.pos
		ins.pos = del.pos
		return []op{ins}, []op{{pos: del.pos, del: before}, {pos: del.pos + n, del: del.del - before}}
	}
	return []op{ins}, []op{del}
}

// kind är vad deltagaren håller på med. Tecken som skrivs eller suddas
// i en följd ångras tillsammans.
type kind int

const (
	kindNone kind = iota
	kindTyping
	kindErasing
)

// begin börjar ett nytt steg att ångra, om inte deltagaren fortsätter
// med samma sak som förut.
func (p *participant) begin(k kind) {
	if k == kindNone || p.doing != k || len(p.undo) == 0 {
		p.undo = append(p.undo, step{})
	}
	p.doing = k
	p.redo = nil
}

// record lägger till hur en ändring tas tillbaka i det pågående steget.
func (p *participant) record(inverse op) {
	top := p.undo.top()
	if n := len(top.ops); n > 0 {
		last := &top.ops[n-1]
		switch {
		case inverse.del > 0 && last.del > 0 && inverse.pos == last.pos+last.del:
			last.del += inverse.del // skrev vidare
			return
		case inverse.del == 0 && last.del == 0 && last.pos == inverse.pos+len(inverse.ins):
			// suddade bakåt
			last.pos, last.ins = inverse.pos, append(append([]rune(nil), inverse.ins...), last.ins...)
			return
		case inverse.del == 0 && last.del == 0 && last.pos == inverse.pos:
			// suddade framåt
			last.ins = append(append([]rune(nil), last.ins...), inverse.ins...)
			return
		}
	}
	top.ops = append(top.ops, inverse)
}

// Undo tar tillbaka deltagarens senaste ändring. Svaret säger om det
// fanns någon.
func (d *Doc) Undo(session int64) bool {
	return d.revert(session, func(p *participant) (from, to *stack) { return &p.undo, &p.redo })
}

// Redo gör om det som senast ångrades.
func (d *Doc) Redo(session int64) bool {
	return d.revert(session, func(p *participant) (from, to *stack) { return &p.redo, &p.undo })
}

func (d *Doc) revert(session int64, stacks func(*participant) (from, to *stack)) bool {
	done := false
	d.edit(session, func(p *participant) error {
		from, to := stacks(p)
		p.doing = kindNone
		for len(*from) > 0 && !done {
			ops := from.top().ops
			*from = (*from)[:len(*from)-1]
			var back step
			for i := len(ops) - 1; i >= 0; i-- {
				o := ops[i]
				if o.pos < 0 || o.pos+o.del > d.size {
					// Ska inte kunna hända. Hellre glömma än krascha.
					*from = nil
					break
				}
				at := d.posAt(o.pos)
				if o.del > 0 {
					back.ops = append(back.ops, d.removeRange(p, at, d.posAt(o.pos+o.del), o.pos))
					p.Pos = at
				} else {
					var inverse op
					inverse, p.Pos = d.insertAt(p, at, o.pos, o.ins)
					back.ops = append(back.ops, inverse)
				}
				p.wantCol = -1
				done = true
			}
			if len(back.ops) > 0 {
				*to = append(*to, back).trim()
			}
		}
		return nil
	})
	return done
}
