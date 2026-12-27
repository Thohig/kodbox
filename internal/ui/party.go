package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/ormtornet"
	"kodbox/internal/party"
)

// partyActs är kommandona som röstar i den gemensamma vandringen.
var partyActs = map[string]string{
	"/norr": ormtornet.ActNorth, "/n": ormtornet.ActNorth,
	"/öster": ormtornet.ActEast, "/ö": ormtornet.ActEast, "/oster": ormtornet.ActEast,
	"/söder": ormtornet.ActSouth, "/s": ormtornet.ActSouth, "/soder": ormtornet.ActSouth,
	"/väster": ormtornet.ActWest, "/v": ormtornet.ActWest, "/vaster": ormtornet.ActWest,
	"/vänta": ormtornet.ActWait, "/vanta": ormtornet.ActWait,
	"/ta": ormtornet.ActTake, "/anfall": ormtornet.ActAttack, "/drick": ormtornet.ActDrink, "/dra": ormtornet.ActPull,
}

// voteNames är kommandot som visas för varje drag.
var voteNames = map[string]string{
	ormtornet.ActNorth: "/norr", ormtornet.ActEast: "/öster", ormtornet.ActSouth: "/söder", ormtornet.ActWest: "/väster",
	ormtornet.ActWait: "/vänta", ormtornet.ActTake: "/ta", ormtornet.ActAttack: "/anfall", ormtornet.ActDrink: "/drick", ormtornet.ActPull: "/dra",
}

type (
	partyTick    struct{ owner *chat }
	partyStarted struct {
		owner *chat
		err   error
	}
)

const partyOpens = "Reser ett torn ..."

// startParty startar vandringen. Tornet kan dröja med svaret, så det sker
// vid sidan av.
func (c *chat) startParty() (tea.Cmd, error) {
	e, channel := c.env, c.channel().ID
	if err := e.deps.Core.TowerChannel(e.account.ID, channel); err != nil {
		return nil, err
	}
	p, id, name := e.deps.Party, e.account.ID, e.account.Name
	return func() tea.Msg { return partyStarted{c, p.Start(channel, id, name)} }, nil
}

func (c *chat) stopParty() error {
	e, channel := c.env, c.channel().ID
	if err := e.deps.Core.TowerChannel(e.account.ID, channel); err != nil {
		return err
	}
	return e.deps.Party.Stop(channel, e.account.ID, e.account.Name, e.deps.Core.CanModerate(e.account.ID, channel))
}

func (c *chat) votePartyAct(act string) error {
	e, channel := c.env, c.channel().ID
	if err := e.deps.Core.TowerChannel(e.account.ID, channel); err != nil {
		return err
	}
	return e.deps.Party.Vote(channel, e.account.ID, e.account.Name, act)
}

func (c *chat) loadParty() {
	c.party = c.env.deps.Party.View(c.channel().ID)
	if c.party == nil {
		c.mapOpen = false
	}
}

// partyClock ritar om rutan varje sekund, så länge en vandring pågår i
// kanalen man ser.
func (c *chat) partyClock() tea.Cmd {
	if c.party == nil || c.partyTimer {
		return nil
	}
	c.partyTimer = true
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return partyTick{c} })
}

// partyLines är rutan med vandringen, överst i chatten. Den får högst
// hälften av raderna.
func (c *chat) partyLines() []string {
	v := c.party
	if v == nil {
		return nil
	}
	width := c.width()
	room := min((c.env.bodyHeight()-4)/2, 10)
	st := v.State
	me, _ := st.Me()
	title := "Ormtornet"
	if me.Name != "" {
		title += " · " + string(me.Name)
	}
	if room < 5 { // bara det nödvändigaste
		return []string{ansi.Truncate(c.partyStatus(v), width, "…"), ansi.Truncate(c.partyVotes(v, 1)[0], width, "…")}
	}
	inner := max(width-4, 10)
	lines := []string{c.partyStatus(v)}
	votes := c.partyVotes(v, map[bool]int{true: 3, false: 2}[room >= 10])
	var middle []string
	add := func(text string, rows int) {
		if text == "" {
			return
		}
		wrapped := strings.Split(wrap(text, inner), "\n")
		if len(wrapped) > rows {
			wrapped = wrapped[:rows]
			wrapped[rows-1] = ansi.Truncate(strings.TrimRight(wrapped[rows-1], " "), inner-2, "") + " …"
		}
		middle = append(middle, wrapped...)
	}
	playing := v.Got && st.Phase == ormtornet.PhasePlay && me.Status == ormtornet.StatusIn
	var ways []string
	if text := partyWays(st); playing && text != "" {
		ways = strings.Split(wrap(text, inner), "\n")
		ways = ways[:min(len(ways), 2)]
	}
	left := min(max(room-3-len(votes)-len(ways), 1), 2)
	if v.Answer != "" {
		add(styleError.Render(v.Answer), left)
	} else {
		add(styleKey.Render(strings.Join(v.Happened, " ")), left)
	}
	free := room - 3 - len(votes) - len(middle) - len(ways)
	if playing && free > 0 {
		add(joinText(" ", v.Room.Text, v.Room.Here, v.Room.Heard), free)
	}
	lines = append(lines, middle...)
	lines = append(lines, ways...)
	for _, line := range votes {
		lines = append(lines, ansi.Truncate(line, inner, "…"))
	}
	return strings.Split(box(title, lines, width), "\n")
}

func (c *chat) partyStatus(v *party.View) string {
	st := v.State
	me, _ := st.Me()
	switch {
	case v.Lost:
		return styleError.Render("Tornet svarar inte. Försöker igen ...")
	case !v.Got:
		return styleDim.Render("Går mot tornet ...")
	case st.Phase != ormtornet.PhasePlay:
		return styleDim.Render("Vid tornets fot. Vandringen börjar strax.")
	}
	parts := []string{fmt.Sprintf("Runda %d", st.Round)}
	if left := time.Until(v.Deadline); st.DeadlineMs > 0 && !st.Paused {
		parts = append(parts, fmt.Sprintf("%d s", max(int((left+time.Second-1)/time.Second), 0)))
	}
	life := fmt.Sprintf("Liv %d/%d", st.HP, st.MaxHP)
	if st.HP <= 2 {
		life = styleError.Render(life)
	}
	parts = append(parts, life, fmt.Sprintf("Guld %d", max(me.Treasure, 0)), fmt.Sprintf("Sol %d", st.Sun))
	if st.Potions > 0 {
		parts = append(parts, fmt.Sprintf("Dryck %d", st.Potions))
	}
	return strings.Join(parts, styleDim.Render(" · "))
}

// partyWays är vägarna ut ur rummet och det som går att göra där.
func partyWays(st ormtornet.State) string {
	var out []string
	r, known := party.Here(st)
	switch {
	case st.Blind():
		out = append(out, "Mörkt, inga dörrar syns")
	case known:
		for i, act := range []string{ormtornet.ActNorth, ormtornet.ActEast, ormtornet.ActSouth, ormtornet.ActWest} {
			if r.Exit == i {
				out = append(out, voteNames[act]+" (ut)")
			} else if r.Doors[i] {
				out = append(out, voteNames[act])
			}
		}
	}
	if st.Fight != nil {
		foe := string(st.Foe)
		me, _ := st.Me()
		for _, m := range st.Monsters {
			if m.X == me.X && m.Y == me.Y {
				foe = fmt.Sprintf("%s, liv %d", m.Name, m.HP)
			}
		}
		out = append([]string{styleError.Render("/anfall (" + foe + ")")}, out...)
	}
	if known && (r.Chamber() || r.Chest || r.Bowl || r.Hide != "") {
		what := map[bool]string{true: "skatt"}[r.Chamber()]
		switch {
		case r.Chest:
			what = "kistan, kräver två"
		case r.Bowl:
			what = "mynten"
		case r.Hide == "tom":
			what = "gömmer halva guldet"
		case r.Hide == "ditt":
			what = "det gömda guldet"
		}
		out = append(out, styleKey.Render("/ta ("+what+")"))
	}
	if st.Pull != "" {
		out = append(out, "/dra")
	}
	return strings.Join(out, " ")
}

// partyVotes är vilka som har röstat på vad, en rad per drag och högst rows
// rader. Det ledande draget står först.
func (c *chat) partyVotes(v *party.View, rows int) []string {
	me, _ := v.State.Me()
	switch {
	case !v.Got || v.State.Phase != ormtornet.PhasePlay:
		return []string{styleDim.Render("/torn sluta avslutar.")}
	case me.Status == ormtornet.StatusOut:
		return []string{fmt.Sprintf("Ute med %d guld! Väntar på de andra.", max(me.Treasure, 0))}
	case me.Status != ormtornet.StatusIn:
		return []string{"Vandraren är död. Väntar på slutet."}
	case len(v.Votes) == 0:
		ask := styleKey.Render("Rösta om draget") + styleDim.Render(" · /karta /vänta /drick")
		if me.AI {
			ask = "Tornet styr stegen. Rösta så tar ni tillbaka dem."
		}
		if len(v.Last) == 0 || rows < 2 {
			return []string{ask}
		}
		var last []string
		for _, vote := range v.Last {
			last = append(last, voteNames[vote.Act]+" "+c.voters(vote))
		}
		return []string{styleDim.Render("Förra: ") + strings.Join(last, styleDim.Render(" · ")), ask}
	}
	var out []string
	for i, vote := range v.Votes {
		act := fmt.Sprintf("%s %d", voteNames[vote.Act], len(vote.Names))
		switch {
		case i > 0:
			act = "  " + act
		case v.Chosen != "":
			act = styleGood.Render("✓ " + act)
		default:
			act = styleGood.Render("▸ " + act)
		}
		line := act + styleDim.Render(": ") + c.voters(vote)
		if i < rows {
			out = append(out, line)
		} else { // fler drag än rader
			out[rows-1] += styleDim.Render(" ·") + strings.TrimPrefix(line, " ")
		}
	}
	return out
}

// voters är namnen på dem som röstade på draget, med det egna markerat.
func (c *chat) voters(vote party.Vote) string {
	names := make([]string, len(vote.Names))
	for i, name := range vote.Names {
		names[i] = name
		if name == c.env.account.Name {
			names[i] = styleKey.Render(name)
		}
	}
	return strings.Join(names, ", ")
}

// partyMap är kartan över det vandraren har sett, exakt rows rader.
func (c *chat) partyMap(rows int) []string {
	lines := towerMap(c.party.State, c.width(), rows)
	for len(lines) < rows {
		lines = append(lines, "")
	}
	return lines[:rows]
}
