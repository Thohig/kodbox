package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	runbox "kodbox/internal/box"
	"kodbox/internal/core"
)

// messageLead är det som står runt namnet i början av en chattrad. Det
// skiljer det servern har slumpat från det någon själv har skrivit: en
// emote börjar alltid med en stjärna, ett tärningsslag med [tärning].
func messageLead(m core.Message) (tag, sep string) {
	switch m.Kind {
	case core.KindEmote:
		return "* ", " "
	case core.KindDice:
		return "[tärning] ", " "
	case core.KindCoin:
		return "[slant] ", " "
	case core.KindCalc:
		return "[räkna] ", ": "
	case core.KindTower:
		return "[torn] ", " "
	case core.KindFilm:
		return "[film] ", ": "
	case core.KindPython:
		return "[python] ", ": "
	case core.KindPoll:
		return "[omröstning] ", " "
	}
	return "", ": "
}

// plainMessage är raden utan klockslag, för huvudmenyn.
func plainMessage(m core.Message) string {
	tag, sep := messageLead(m)
	return styleDim.Render(tag) + styleBold.Render(m.Author) + sep + m.Body
}

// emotes är de färdiga. Den första texten är utan mottagare, den andra
// med: /kram Cia blir "* Bo kramar Cia".
var emotes = map[string][2]string{
	"/vinka":     {"vinkar", "vinkar till"},
	"/skratta":   {"skrattar högt", "skrattar åt"},
	"/kram":      {"delar ut kramar", "kramar"},
	"/applådera": {"applåderar", "applåderar"},
	"/buga":      {"bugar djupt", "bugar för"},
	"/dansa":     {"dansar", "dansar med"},
	"/gråt":      {"gråter en skvätt", "gråter ut hos"},
	"/kaffe":     {"hämtar kaffe", "hämtar kaffe åt"},
}

// post skickar raden som är skriven: ett av de roliga kommandona, eller
// vanlig text. Behörighet och gränser kontrolleras i core.
func (c *chat) post(text string) error {
	k, me, channel := c.env.deps.Core, c.env.account.ID, c.channel().ID
	command, rest, _ := strings.Cut(text, " ")
	rest = strings.TrimSpace(rest)
	command = strings.ToLower(command)
	var err error
	switch command {
	case "/jag", "/me":
		_, err = k.Emote(me, channel, rest)
	case "/tärning", "/tarning", "/slå":
		_, err = k.RollDice(me, channel, rest)
	case "/räkna", "/rakna", "/=":
		_, err = k.Calculate(me, channel, rest)
	case "/slant", "/singla":
		_, err = k.FlipCoin(me, channel)
	case "/fråga", "/fraga":
		_, err = k.StartPoll(me, channel, rest)
	case "/rösta", "/rosta":
		err = k.Vote(me, channel, rest)
	case "/klar":
		err = k.ClosePoll(me, channel)
	default:
		if emote, ok := emotes[command]; ok {
			body := emote[0]
			if rest != "" {
				body = emote[1] + " " + rest
			}
			_, err = k.Emote(me, channel, body)
		} else if act, ok := partyActs[command]; ok && rest == "" {
			err = c.votePartyAct(act)
		} else {
			_, err = k.Post(me, channel, text)
		}
	}
	return err
}

// evalDone kommer när en rad Python från chatten är klar.
type evalDone struct {
	owner   *chat
	command string
	code    string
	err     error
}

// python kör en rad Python i en tom engångscontainer. Svaret visas i
// kanalen där raden skrevs, även om man har gått därifrån under tiden.
// Med /film är svaret bilder som spelas upp.
func (c *chat) python(command, code string) (tea.Cmd, error) {
	e, channel := c.env, c.channel().ID
	code, err := e.deps.Core.StartPython(e.account.ID, channel, code)
	if err != nil {
		return nil, err
	}
	if e.deps.Boxes == nil {
		return nil, core.ErrRunOff
	}
	k, boxes, me := e.deps.Core, e.deps.Boxes, e.account.ID
	return func() tea.Msg {
		if command == "/film" {
			frames, note, err := boxes.Film(context.Background(), me, code)
			if err == nil {
				_, err = k.FinishFilm(me, channel, code, frames, note)
			}
			return evalDone{c, command, code, err}
		}
		res, err := boxes.Eval(context.Background(), me, code)
		if err == nil {
			_, err = k.FinishPython(me, channel, code, res.Output, res.TimedOut, runbox.EvalTimeout)
		}
		return evalDone{c, command, code, err}
	}, nil
}

const pythonRuns = "Python kör ..."

func (c *chat) pythonDone(msg evalDone) tea.Cmd {
	if c.message == pythonRuns {
		c.message, c.good = "", false
	}
	if msg.err == nil {
		return nil
	}
	if c.input.Value() == "" { // så att det går att försöka igen
		c.input.SetValue(msg.command + " " + msg.code)
		c.input.CursorEnd()
	}
	if errors.Is(msg.err, runbox.ErrStart) {
		c.message, c.good = "Det gick inte att starta Python.", false
		return nil
	}
	var cmd tea.Cmd
	c.message, cmd = fail(msg.err)
	c.good = false
	return cmd
}

// helpLines är kommandona i chatten, exakt rows rader.
func helpLines(rows, width int) []string {
	help := [][2]string{
		{"/tärning 2t6", "slå tärning. Bara /tärning slår en"},
		{"/slant", "singla slant"},
		{"/räkna 1250 * 1,25", "räkna ut. Även 25% av 200 och sqrt(2)"},
		{"/python 2**64", "kör en rad Python, om du får köra kod"},
		{"/film ['*'*i for i in range(9)]", "Python som ritar en bild i taget"},
		{"/torn", "vandra ihop i Ormtornet. /torn sluta"},
		{"/norr /ta /anfall", "rösta om vandrarens drag. /karta"},
		{"/fråga Fika? ja, nej", "starta en omröstning"},
		{"/rösta 1", "rösta, eller ändra din röst"},
		{"/klar", "avsluta din omröstning"},
		{"/jag dansar", "visas som * Bo dansar"},
		{"/vinka /kram Cia", "även /skratta /applådera /buga"},
		{"", "/dansa /gråt /kaffe"},
		{"/borta lunch", "visa dig som borta"},
		{"/skriv", "dölj eller visa ditt skrivande"},
		{"/kanaler", "alla kanaler, även de dolda"},
		{"/radera", "ta bort en rad, om du får det"},
	}
	var out []string
	for _, h := range help {
		out = append(out, ansi.Truncate(styleKey.Render(pad(h[0], 22))+h[1], width, "…"))
	}
	if len(out) > rows {
		out = out[:rows]
	}
	for len(out) < rows {
		out = append(out, "")
	}
	return out
}

// updatePicking är valet i listan över alla kanaler.
func (c *chat) updatePicking(key tea.KeyPressMsg) {
	all := c.allChannels()
	switch key.String() {
	case "esc":
		c.picking = false
	case "up":
		c.pick = max(c.pick-1, 0)
	case "down":
		c.pick = min(c.pick+1, max(len(all)-1, 0))
	case "enter":
		c.picking = false
		if c.pick >= len(all) {
			return // listan blev kortare under tiden
		}
		c.wanted = all[c.pick].ID
		c.loadChannels()
		for i, ch := range c.channels {
			if ch.ID == c.wanted {
				c.open(i)
				return
			}
		}
	}
}

func (c *chat) allChannels() []core.Channel {
	return append(slices.Clone(c.channels), c.hidden...)
}

// channelLines är listan över alla kanaler, de dolda sist, exakt rows
// rader.
func (c *chat) channelLines(rows int) []string {
	all := c.allChannels()
	var out []string
	start, end := window(len(all), c.pick, rows)
	for i := start; i < end; i++ {
		ch := all[i]
		marker, name := "  ", "#"+ch.Name
		if i == c.pick {
			marker, name = styleKey.Render("› "), styleBold.Render(name)
		}
		if i >= len(c.channels) {
			name += styleDim.Render("  dold, inget nytt på ett dygn")
		} else if n := c.unread[ch.ID]; n > 0 {
			name += styleGood.Render(fmt.Sprintf("  %d olästa", n))
		}
		out = append(out, ansi.Truncate(marker+name, c.width(), "…"))
	}
	for len(out) < rows {
		out = append(out, "")
	}
	return out
}
