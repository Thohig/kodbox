package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// chatCommand är ett kommando i chatten, som det visas i /hjälp och i rutan
// som kommer när man börjar skriva det.
type chatCommand struct {
	names   string // det som går att börja skriva, med mellanslag emellan
	example string
	help    string
	vote    bool // röst i den gemensamma vandringen, visas bara under en sådan
}

var chatCommands = []chatCommand{
	{names: "/norr /öster /söder /väster /n /ö /s /v", example: "/norr /öster", help: "gå. Även /söder och /väster", vote: true},
	{names: "/ta", example: "/ta", help: "ta skatten i rummet", vote: true},
	{names: "/anfall", example: "/anfall", help: "slå mot varelsen", vote: true},
	{names: "/vänta /drick /dra", example: "/vänta /drick", help: "stå still, eller drick en dryck", vote: true},
	{names: "/karta", example: "/karta", help: "visa rummen ni har sett", vote: true},
	{names: "/tärning /slå", example: "/tärning 2t6", help: "slå två tärningar med sex sidor"},
	{names: "/slant /singla", example: "/slant", help: "singla slant"},
	{names: "/räkna /=", example: "/räkna 1250 * 1,25", help: "räkna. Även 25% av 200 och sqrt(2)"},
	{names: "/python", example: "/python 2**64", help: "kör en rad Python"},
	{names: "/film", example: "/film ['3','2','1']", help: "Python som ritar en bild i taget"},
	{names: "/torn", example: "/torn", help: "vandra ihop i Ormtornet"},
	{names: "/fråga", example: "/fråga Fika? ja, nej", help: "starta en omröstning"},
	{names: "/rösta", example: "/rösta 1", help: "rösta, eller ändra din röst"},
	{names: "/klar", example: "/klar", help: "avsluta din omröstning"},
	{names: "/jag /me", example: "/jag dansar", help: "visas som * Bo dansar"},
	{names: "/vinka /kram", example: "/vinka /kram Cia", help: "även /skratta /applådera /buga"},
	{names: "/skratta /applådera /buga /dansa /gråt /kaffe", example: "/dansa /gråt", help: "och /kaffe. Skriv gärna ett namn efter"},
	{names: "/borta", example: "/borta lunch", help: "visa dig som borta"},
	{names: "/skriv", example: "/skriv", help: "dölj eller visa ditt skrivande"},
	{names: "/kanaler", example: "/kanaler", help: "alla kanaler, även de dolda"},
	{names: "/radera", example: "/radera", help: "ta bort en rad, om du får det"},
	{names: "/hjälp", example: "/hjälp", help: "visa alla kommandon"},
}

func (c chatCommand) line(column, width int) string {
	return ansi.Truncate(styleKey.Render(pad(c.example, column))+c.help, width, "…")
}

// plainLetters gör att kommandona hittas även utan prickar och ringar.
var plainLetters = strings.NewReplacer("å", "a", "ä", "a", "ö", "o")

// matching är kommandona som passar det som är skrivet. Efter ett
// mellanslag är kommandot valt, och då passar bara det.
func matching(typed string, walking bool) []chatCommand {
	if !strings.HasPrefix(typed, "/") {
		return nil
	}
	word, _, chosen := strings.Cut(typed, " ")
	word = strings.ToLower(word)
	var out []chatCommand
	for _, command := range chatCommands {
		if command.vote && !walking {
			continue
		}
		for _, name := range strings.Fields(command.names + " " + plainLetters.Replace(command.names)) {
			if name == word || !chosen && strings.HasPrefix(name, word) {
				out = append(out, command)
				break
			}
		}
	}
	return out
}

// commandLines är rutan med kommandon som passar det man skriver. Den syns
// bara medan man skriver ett kommando. Är det ont om rader har den ingen ram.
func (c *chat) commandLines() []string {
	if c.selecting || c.picking || c.help || c.mapOpen {
		return nil
	}
	found := matching(c.input.Value(), c.party != nil)
	room := (c.env.bodyHeight() - 4 - len(c.partyLines())) / 2
	if len(found) == 0 || room < 1 {
		return nil
	}
	width := c.width()
	inner := max(width-4, 1)
	bare := room < 5 // ramen skulle ta för många av raderna
	if bare {
		inner = width
	} else {
		room = min(room-2, 6)
	}
	title := "Kommandon"
	if len(found) > room {
		title += fmt.Sprintf(" · %d av %d, skriv mer", room, len(found))
		found = found[:room]
	}
	column := 0
	for _, command := range found {
		column = max(column, len([]rune(command.example))+2)
	}
	var lines []string
	for _, command := range found {
		lines = append(lines, command.line(column, inner))
	}
	if bare {
		return lines
	}
	return strings.Split(box(title, lines, width), "\n")
}

// helpLines är kommandona i chatten, exakt rows rader.
func helpLines(rows, width int) []string {
	out := make([]string, 0, rows)
	for _, command := range chatCommands {
		if !command.vote && len(out) < rows {
			out = append(out, command.line(22, width))
		}
	}
	for len(out) < rows {
		out = append(out, "")
	}
	return out
}
