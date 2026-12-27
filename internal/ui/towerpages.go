package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"kodbox/internal/ormtornet"
)

// pages är text i flera flikar som man bläddrar i: Vandrarens bok, väskan,
// de tidigare rundorna och slutet i Ormtornet.
type pages struct {
	name string // vad det är, för skärmens rubrik
	tabs []page
	at   int
	pager
	width int // bredden raderna är brutna för, 0 = inte än
}

// page är en flik: stycken som bryts till skärmens bredd, med en tomrad
// mellan. fixed: raderna är färdiga och bryts inte (kartan).
type page struct {
	name  string
	paras []string
	fixed bool
	// replay: fliken är reprisen, som ritas om för varje runda.
	replay *towerReplay
}

// update bläddrar. Svaret säger om tangenten användes.
func (p *pages) update(key tea.KeyPressMsg, rows int) bool {
	step := 0
	switch key.String() {
	case "right", "tab":
		step = 1
	case "left", "shift+tab":
		step = len(p.tabs) - 1
	default:
		if r := p.replay(); r != nil {
			return r.update(key)
		}
		return p.pager.update(key, rows-2)
	}
	p.at = (p.at + step) % len(p.tabs)
	p.width, p.top = 0, 0
	if r := p.replay(); r != nil {
		r.open()
	}
	return true
}

func (p *pages) view(width, rows int) string {
	tab := p.tabs[p.at]
	if tab.replay != nil {
		p.lines, p.top = tab.replay.view(width, rows-2), 0
	} else if p.width != width {
		p.width = width
		if tab.fixed {
			p.lines = tab.paras
		} else {
			p.lines = strings.Split(wrap(strings.Join(tab.paras, "\n\n"), width), "\n")
		}
	}
	var names []string
	for i, t := range p.tabs {
		if i == p.at {
			names = append(names, styleKey.Render("["+t.name+"]"))
		} else {
			names = append(names, styleDim.Render(" "+t.name+" "))
		}
	}
	head := strings.Join(names, "")
	if lipgloss.Width(head) > width {
		head = styleKey.Render("["+tab.name+"]") + styleDim.Render(fmt.Sprintf(" %d/%d", p.at+1, len(p.tabs)))
	}
	if len(p.tabs) == 1 {
		head = styleTitle.Render(tab.name)
	}
	if pos := p.position(rows - 2); pos != "" && lipgloss.Width(head)+lipgloss.Width(pos)+2 <= width {
		head += strings.Repeat(" ", width-lipgloss.Width(head)-lipgloss.Width(pos)) + pos
	}
	return head + "\n\n" + p.pager.view(width, rows-2)
}

// replay är reprisen när dess flik är framme, annars nil.
func (p *pages) replay() *towerReplay { return p.tabs[p.at].replay }

func (p *pages) hints(back string) string {
	if r := p.replay(); r != nil {
		return hintLine(append(r.hints(), hint("←→", "flik"), hint("Esc", back))...)
	}
	hints := []string{hint("↑↓", "bläddra")}
	if len(p.tabs) > 1 {
		hints = append([]string{hint("←→", "flik")}, hints...)
	}
	return hintLine(append(hints, hint("Esc", back))...)
}

// joinText fogar ihop det som inte är tomt.
func joinText(sep string, parts ...ormtornet.Text) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, string(p))
		}
	}
	return strings.Join(out, sep)
}

func classText(c ormtornet.Class) string {
	return styleBold.Render(string(c.Name)) + styleDim.Render(fmt.Sprintf("  Kraft %d · Försvar %d · Drycker %d", c.Attack, c.Defence, c.Potions)) +
		"\n" + string(c.About) + "\n" + styleGood.Render("+ ") + string(c.Strength) + "\n" + styleError.Render("- ") + string(c.Weakness)
}

// bookPages är Vandrarens bok.
func bookPages(b ormtornet.Book) *pages {
	basics := page{name: "Grunder"}
	for _, c := range b.Basics {
		basics.paras = append(basics.paras, styleTitle.Render(string(c.Title))+"\n"+string(c.Text))
	}
	basics.paras = append(basics.paras, styleTitle.Render("Kartan")+"\n"+mapLegend)
	classes := page{name: "Klasser"}
	for _, c := range b.Classes {
		classes.paras = append(classes.paras, classText(c))
	}
	p := &pages{name: "Vandrarens bok", tabs: []page{basics, classes}}
	for _, s := range b.Pages {
		tab := page{name: s.Title}
		if s.Intro != "" {
			tab.paras = append(tab.paras, styleDim.Render(s.Intro))
		}
		for _, c := range s.Cards {
			lines := []string{styleBold.Render(string(c.Title))}
			add := func(label string, t ormtornet.Text) {
				if t != "" {
					lines = append(lines, styleDim.Render(label)+string(t))
				}
			}
			add("", c.Text)
			add("", c.About)
			add("Fogat av: ", ormtornet.Text(joinText(", ", c.Parts...)))
			add("Efteråt: ", c.Trace)
			add("Förbannelsen: ", c.Curse)
			add("När det vänder: ", c.Turned)
			tab.paras = append(tab.paras, strings.Join(lines, "\n"))
		}
		p.tabs = append(p.tabs, tab)
	}
	return p
}

const mapLegend = "@ är du och siffrorna de andra vandrarna. En bokstav är en varelse. " +
	"$ skattkammaren, = en kista med två lås, u en skål med mynt, * ditt gömda guld, x en fälla som har slagit till, ▒ ett rum som har rasat. " +
	"En lucka i muren är en dörr, och ═ eller ║ en port ut."

// bagPages är väskan och den egna klassen.
func bagPages(st ormtornet.State) *pages {
	bag := page{name: "Väskan"}
	for _, it := range st.Items {
		name := styleBold.Render(string(it.Name))
		if it.Attack != 0 {
			name += styleDim.Render(fmt.Sprintf("  Kraft %+d", it.Attack))
		}
		if it.Defence != 0 {
			name += styleDim.Render(fmt.Sprintf("  Försvar %+d", it.Defence))
		}
		if it.Cursed {
			name += styleError.Render("  förbannat")
		}
		bag.paras = append(bag.paras, name+"\n"+string(it.About))
	}
	if len(st.Items) == 0 {
		bag.paras = []string{styleDim.Render(fmt.Sprintf("Väskan är tom. Du kan bära %d föremål.", st.MaxItems))}
	}
	p := &pages{name: "Väskan", tabs: []page{bag}}
	if st.Class != nil {
		p.tabs = append(p.tabs, page{name: "Klassen", paras: []string{classText(*st.Class)}})
	}
	return p
}

// journeyPage är den egna vandringen, runda för runda. newest: den senaste
// rundan först, som under vandringen.
func journeyPage(j ormtornet.Journey, newest bool) page {
	tab := page{name: "Din vandring"}
	for i := range j.Rounds {
		r := j.Rounds[i]
		if newest {
			r = j.Rounds[len(j.Rounds)-1-i]
		}
		head := fmt.Sprintf("Runda %d", r.Round)
		switch {
		case r.Round == 0:
			head = "Vandringen börjar"
		case r.To > r.Round:
			head = fmt.Sprintf("Runda %d–%d", r.Round, r.To)
		}
		if r.Tower {
			head += " (tornet styrde dina steg)"
		}
		lines := []string{styleTitle.Render(head)}
		if room := joinText(" ", r.Room, r.Here, r.Heard); room != "" {
			lines = append(lines, styleDim.Render(room))
		}
		for _, c := range r.Cards {
			lines = append(lines, cardText(c))
		}
		for _, l := range r.Lines {
			lines = append(lines, "· "+string(l.Text))
		}
		tab.paras = append(tab.paras, strings.Join(lines, "\n"))
	}
	if j.Death != "" {
		tab.paras = append(tab.paras, styleError.Render(string(j.Death)))
	}
	if j.Stats != "" && !newest {
		tab.paras = append(tab.paras, string(j.Stats))
	}
	if len(tab.paras) == 0 {
		tab.paras = []string{styleDim.Render("Inget har hänt än.")}
	}
	return tab
}

func cardText(c ormtornet.Card) string {
	text := styleKey.Render(string(c.Title))
	if c.Text != "" {
		text += ": " + string(c.Text)
	}
	return text
}
