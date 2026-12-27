package ui

import (
	"fmt"
	"slices"
	"strings"

	"kodbox/internal/ormtornet"
)

// winnerText säger vem som vann. Flera kan dela på segern, och ingen vinner
// när ingen har fått ut något guld.
func winnerText(st ormtornet.State) string {
	me, _ := st.Me()
	var names []string
	gold, mine := 0, false
	for _, r := range st.Results {
		if r.Winner {
			names, gold = append(names, string(r.Name)), r.Treasure
			mine = mine || r.Name == me.Name
		}
	}
	star := styleKey.Render("★ ")
	switch {
	case len(names) == 0:
		return styleBold.Render("Ingen vann.") + " Inget guld kom ut ur tornet."
	case len(names) > 1:
		last := len(names) - 1
		return star + styleKey.Render(strings.Join(names[:last], ", ")+" och "+names[last]+" delar segern") + fmt.Sprintf(" med %d guld var.", gold)
	case mine:
		return star + styleKey.Render("Du vann") + fmt.Sprintf(" med %d guld!", gold)
	}
	return star + styleKey.Render(names[0]+" vann") + fmt.Sprintf(" med %d guld.", gold)
}

// endPages är slutet: placeringen, krönikan med allas böcker, reprisen,
// epilogen, den egna vandringen och hela tornet.
func endPages(st ormtornet.State) *pages {
	p := &pages{name: "Vandringen är slut", tabs: []page{resultPage(st)}}

	books := page{name: "Krönikan"}
	for _, s := range st.Books {
		books.paras = append(books.paras, styleTitle.Render("── "+string(s.Name)+" ──"))
		for _, part := range s.Parts {
			var head []string
			if part.Round > 0 {
				head = append(head, styleDim.Render(fmt.Sprintf("Runda %d", part.Round)))
			}
			if part.Card != nil && part.Card.Title != "" {
				head = append(head, styleKey.Render(string(part.Card.Title)))
			}
			text := strings.Join(head, styleDim.Render(" · "))
			if text != "" && part.Text != "" {
				text += "\n"
			}
			books.paras = append(books.paras, text+string(part.Text))
		}
		var gold []string
		for _, g := range s.Gold {
			gold = append(gold, styleDim.Render(fmt.Sprintf("Runda %d  %+d → %d  ", g.Round, g.Amount, g.Total))+string(g.Text))
		}
		if len(gold) > 0 {
			books.paras = append(books.paras, strings.Join(gold, "\n"))
		}
	}
	if len(books.paras) > 0 {
		p.tabs = append(p.tabs, books)
	}
	if st.Replay != nil {
		p.tabs = append(p.tabs, page{name: "Reprisen", replay: newTowerReplay(st)})
	}

	truth := page{name: "Sanningen"}
	for _, l := range st.Epilogue {
		truth.paras = append(truth.paras, string(l.Text))
	}
	if len(truth.paras) > 0 {
		p.tabs = append(p.tabs, truth)
	}
	if st.Journey != nil {
		p.tabs = append(p.tabs, journeyPage(*st.Journey, false))
	}
	if len(st.Rooms) > 0 {
		p.tabs = append(p.tabs, page{name: "Tornet", fixed: true, paras: towerMap(st, 4*st.Size+1, 2*st.Size+1)})
	}
	return p
}

// resultPage är placeringen, med vars och ens titel och största stund.
func resultPage(st ormtornet.State) page {
	me, _ := st.Me()
	tab := page{name: "Placeringen"}
	for _, r := range st.Results {
		name := styleBold.Render(string(r.Name))
		if r.Name == me.Name {
			name = styleAccent.Render(string(r.Name)) + styleDim.Render(" (du)")
		}
		place := "    "
		switch {
		case r.Winner:
			place = styleKey.Render("  ★ ")
		case r.Place > 0:
			place = fmt.Sprintf("%2d. ", r.Place)
		}
		row := place + name + "  " + resultText(r)
		if r.AI {
			row += styleDim.Render("  ~ AI spelade en del")
		}
		if i := slices.IndexFunc(st.People, func(p ormtornet.Person) bool { return p.Name == r.Name }); i >= 0 {
			if about := joinText(". ", st.People[i].Title, st.People[i].Moment); about != "" {
				row += "\n" + styleDim.Render(about)
			}
		}
		tab.paras = append(tab.paras, row)
	}
	if len(tab.paras) == 0 {
		tab.paras = []string{styleDim.Render("Ingen kom ut.")}
	}
	return tab
}

func resultText(r ormtornet.Result) string {
	switch {
	case r.Saved && r.Status == ormtornet.StatusDead:
		return fmt.Sprintf("drogs in och dog, %d guld säkert ute", r.Treasure)
	case r.Saved:
		return fmt.Sprintf("drogs in och blev kvar, %d guld säkert ute", r.Treasure)
	case r.Status == ormtornet.StatusDead:
		return "död"
	case r.Status == ormtornet.StatusLost && r.Treasure > 0:
		return fmt.Sprintf("förlorad med %d guld", r.Treasure)
	case r.Status == ormtornet.StatusLost:
		return "förlorad"
	case r.Treasure == 0:
		return "tomhänt"
	}
	return fmt.Sprintf("%d guld", r.Treasure)
}
