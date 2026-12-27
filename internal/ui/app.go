// Package ui är Kodbox gränssnitt: ett Bubble Tea-program per anslutning.
//
// App är ramen. Den äger fönsterstorleken, ritar rubrik och fotrad och
// visar en skärm i taget. Varje skärm ligger i en egen fil. En ny funktion
// (privata meddelanden, anslagstavla, doors ...) blir en ny skärm och en
// rad i menyn.
//
// Gränssnittet bestämmer aldrig vad någon får göra. Det frågar core, som
// kontrollerar behörigheten vid varje anrop.
package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"golang.org/x/crypto/ssh"

	runbox "kodbox/internal/box"
	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/door"
	"kodbox/internal/edit"
	filestore "kodbox/internal/files"
	"kodbox/internal/github"
	"kodbox/internal/hub"
	"kodbox/internal/limits"
	"kodbox/internal/mail"
	"kodbox/internal/ormtornet"
	"kodbox/internal/party"
	"kodbox/internal/repo"
	"kodbox/internal/sysinfo"
	"kodbox/internal/weather"
)

// Deps är det som är gemensamt för alla anslutningar.
type Deps struct {
	Core     *core.Core
	Hub      *hub.Hub
	Limits   config.Limits
	CodeRate *limits.Rate // kodförsök per IP

	Docs            *edit.Rooms         // dokument som är öppna i editorn
	Doors           *door.Registry      // program som går att starta inifrån Kodbox
	Repos           *repo.Store         // projektens Git-arkiv
	GitHub          *github.Client      // nil = GitHub är inte påslaget på servern
	Mail            *mail.Client        // nil = e-post är inte påslaget på servern
	Boxes           *runbox.Runner      // nil = servern kör inte kod i containrar
	Files           *filestore.Store    // nil = filarkivet är inte påslaget på servern
	FileLimits      config.Files        // filarkivets gränser, för att visa dem
	Tower           *ormtornet.Client   // nil = spelet Ormtornet är inte påslaget på servern
	Party           *party.Manager      // den gemensamma vandringen i chatten, nil utan Ormtornet
	Weather         *weather.Client     // nil = väderrutan är inte påslagen på servern
	Host            string              // serverns adress, för att visa hur man klonar
	MaxProjectBytes int64               // gränsen för ett projekts storlek, 0 = ingen
	Server          func() sysinfo.Info // uppgifter om servern, nil = visas inte
}

// Conn beskriver en anslutning.
type Conn struct {
	Key           ssh.PublicKey
	IP            string
	Width, Height int

	// Account och Client är satta när nyckeln hör till ett konto.
	// Annars börjar anslutningen på kodskärmen.
	Account *core.Account
	Client  *hub.Client

	// Join anropas när en gäst har fått ett konto, och gör sessionen
	// till en inloggad session.
	Join func(core.Account) (*hub.Client, error)

	// Door lämnar över terminalen till ett program utanför Kodbox och
	// säger till med done när den är tillbaka. Nil: det går inte här.
	Door func(p door.Program, who door.Caller, size door.Window, done func(error) tea.Msg) tea.Cmd

	// Resume är platsen sessionen stod på när Kodbox senast startades
	// om, så som App.Position gav den. Tom betyder börja från början.
	Resume []byte
}

// Position är var i programmet en session står. Den följer med över en
// omstart av Kodbox, så att man kommer tillbaka dit man var.
type Position struct {
	Screen  string `json:"screen"`
	Channel int64  `json:"channel,omitempty"` // chatten: vilken kanal
	Input   string `json:"input,omitempty"`   // chatten: den halvskrivna raden
	Offset  int    `json:"offset,omitempty"`  // chatten och filer: hur långt man har bläddrat

	Project int64  `json:"project,omitempty"` // projektskärmarna: vilket projekt
	Rev     string `json:"rev,omitempty"`     // filer och historik: gren eller commit
	Path    string `json:"path,omitempty"`    // filer: mapp eller fil
	Col     int    `json:"col,omitempty"`     // editorn: markörens kolumn (raden står i Offset)
	Area    int64  `json:"area,omitempty"`    // filarkivet: vilken area

	Note  int64  `json:"note,omitempty"`  // anslagstavlan: vilken lapp
	Reply int64  `json:"reply,omitempty"` // anslagstavlan: svaret som ändras
	Write string `json:"write,omitempty"` // anslagstavlan: vad som skrivs, med texten i Input
	Title string `json:"title,omitempty"` // anslagstavlan: rubriken som skrivs

	Tower *towerSeat `json:"tower,omitempty"` // Ormtornet: tornet och vandraren
}

// KickMsg skickas utifrån när linjen ska brytas.
type KickMsg struct{ Reason string }

// screen är en skärm i programmet. En skärm kan dessutom ha init() tea.Cmd,
// som körs när den öppnas, och close(), som körs när den lämnas.
type screen interface {
	title() string
	hints() string // tangenter, visas på fotraden
	update(msg tea.Msg) (screen, tea.Cmd)
	view() string // ska rymmas inom env.width × env.bodyHeight()
}

// env är det skärmarna delar på.
type env struct {
	deps          Deps
	conn          Conn
	account       core.Account // den inloggade; tomt för en gäst
	client        *hub.Client
	width, height int
	unread        int // chattrader från andra som sessionen inte har läst
	missed        int // chattrader som kom medan sessionen var borta

	seat towerSeat // vandraren i Ormtornet, så att man kan gå tillbaka till sitt torn
}

// countUnread räknar om olästa chattrader från databasen.
func (e *env) countUnread() {
	e.unread = 0
	news, err := e.deps.Core.SinceLast(e.account.ID, 0)
	if err != nil {
		return
	}
	for _, n := range news {
		e.unread += n.Unread
	}
}

// bodyHeight är höjden som blir över åt skärmen: allt utom rubrik,
// linje och fotrad.
func (e *env) bodyHeight() int { return max(e.height-3, 1) }

// narrow gäller smala terminaler, till exempel en mobil på högkant.
func (e *env) narrow() bool { return e.width < 60 }

type (
	navMsg    struct{ open func(*env) screen }
	hangUpMsg struct{ farewell string }
)

// goTo byter skärm. Den nya skärmen skapas först när den gamla har
// stängts, så att den ser det den gamla sparade (till exempel läsmärken).
func goTo[S screen](open func(*env) S) tea.Cmd {
	return func() tea.Msg {
		return navMsg{func(e *env) screen { return open(e) }}
	}
}

// hangUp avslutar sessionen. Texten skrivs ut när skärmen har återställts.
func hangUp(farewell string) tea.Cmd { return func() tea.Msg { return hangUpMsg{farewell} } }

// fail tar hand om ett fel från core. Är kontot avstängt bryts linjen,
// annars får skärmen visa felet.
func fail(err error) (text string, cmd tea.Cmd) {
	if errors.Is(err, core.ErrDisabled) {
		return "", hangUp("Linjen bröts: kontot är avstängt.")
	}
	return err.Error(), nil
}

type App struct {
	env      *env
	screen   screen
	farewell string
}

func New(deps Deps, conn Conn) App {
	e := &env{deps: deps, conn: conn, width: conn.Width, height: conn.Height}
	if conn.Account == nil {
		return App{env: e, screen: newGuest(e)}
	}
	e.account, e.client = *conn.Account, conn.Client
	e.countUnread()
	a := App{env: e, screen: resume(e, conn.Resume)}
	a.tell()
	return a
}

// resume öppnar skärmen sessionen stod på före en omstart. Platsen är
// bara en önskan: allt den pekar på kontrolleras som vanligt, och går
// det inte att komma dit hamnar man i huvudmenyn.
func resume(e *env, saved []byte) screen {
	var pos Position
	if len(saved) == 0 || json.Unmarshal(saved, &pos) != nil {
		return newMenu(e)
	}
	switch pos.Screen {
	case "chat":
		return resumeChat(e, pos)
	case "board":
		return resumeBoard(e, pos)
	case "who":
		return newWho(e)
	case "info":
		return newInfo(e)
	case "projects":
		return newProjects(e)
	case "project":
		return newProject(e, pos.Project)
	case "files":
		return resumeFiles(e, pos)
	case "edit":
		return resumeEditor(e, pos)
	case "doors":
		return newDoors(e)
	case "ormtornet":
		return resumeTower(e, pos)
	case "mail":
		return newMail(e)
	case "github":
		return newGitHub(e, pos.Project)
	case "runs":
		return newRuns(e, pos.Project)
	case "archive":
		return resumeArchive(e, pos)
	case "history":
		return resumeHistory(e, pos)
	case "keys":
		return newKeys(e)
	case "sysop":
		if e.account.IsSysop() {
			return newSysop(e)
		}
	}
	return newMenu(e)
}

// Position är platsen att komma tillbaka till efter en omstart. Den är
// tom för en gäst och i huvudmenyn.
func (a App) Position() []byte {
	s, ok := a.screen.(interface{ position() Position })
	if !ok || a.env.client == nil {
		return nil
	}
	data, err := json.Marshal(s.position())
	if err != nil {
		return nil
	}
	return data
}

// Farewell är avskedet som ska skrivas ut när programmet har avslutats.
func (a App) Farewell() string { return a.farewell }

// Close låter skärmen spara det som ska sparas. Anropas när man byter
// skärm och när sessionen tar slut, hur den än tar slut.
func (a App) Close() {
	if s, ok := a.screen.(interface{ close() }); ok {
		s.close()
	}
}

func (a App) Init() tea.Cmd {
	if s, ok := a.screen.(interface{ init() tea.Cmd }); ok {
		return s.init()
	}
	return nil
}

func (a App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.env.width, a.env.height = msg.Width, msg.Height
	case KickMsg:
		a.farewell = msg.Reason
		return a, tea.Quit
	case hangUpMsg:
		a.farewell = msg.farewell
		return a, tea.Quit
	case navMsg:
		a.Close()
		a.env.countUnread() // den gamla skärmen kan ha sparat läsmärken
		a.screen = msg.open(a.env)
		a.tell()
		if s, ok := a.screen.(interface{ init() tea.Cmd }); ok {
			return a, s.init()
		}
		return a, nil
	case hub.Posted:
		// Räknas här i stället för i databasen, så att en chattrad inte
		// kostar en fråga per inloggad.
		if msg.AccountID != a.env.account.ID {
			a.env.unread++
			if a.env.deps.Hub.IsAway(a.env.client) {
				a.env.missed++
			}
		}
	case hub.Arrived:
		if a.env.account.Chime {
			return a, tea.Raw("\a")
		}
		return a, nil
	case hub.Deleted, hub.ChannelsChanged, hub.AccountChanged:
		if a.env.client != nil {
			a.env.countUnread()
		}
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return a, hangUp(goodbye(a.env))
		}
		// Varje tangent visar att man är här. Den som var borta får
		// veta vad som hänt under tiden.
		if e := a.env; e.client != nil {
			back, missed := e.deps.Hub.Touch(e.client), e.missed
			e.missed = 0
			var cmd tea.Cmd
			a.screen, cmd = a.screen.update(msg)
			if s, ok := a.screen.(interface{ welcomeBack(missed int) }); ok && back {
				s.welcomeBack(missed)
			}
			return a, cmd
		}
	}
	var cmd tea.Cmd
	a.screen, cmd = a.screen.update(msg)
	return a, cmd
}

func goodbye(e *env) string {
	if e.client == nil {
		return "Välkommen åter!"
	}
	return "Tack för besöket, " + e.account.Name + ". Välkommen åter!"
}

const minWidth, minHeight = 24, 8

func (a App) View() tea.View {
	e := a.env
	var content string
	if e.width < minWidth || e.height < minHeight {
		content = clip("Terminalen är\nför liten.", e.width, e.height)
	} else {
		content = a.frame()
	}
	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = "Kodbox"
	return v
}

// frame ritar rubrik, skärmens innehåll och fotrad så att de fyller
// fönstret exakt.
func (a App) frame() string {
	e := a.env
	left := styleTitle.Render("KODBOX") + styleDim.Render(" · ") + styleBold.Render(a.screen.title())
	// Till höger står namnet, och utanför chatten också om det finns
	// något nytt att läsa där. Det som inte ryms faller bort i tur och
	// ordning: först orden, sedan namnet.
	var rights []string
	if e.client != nil {
		name := styleAccent.Render(e.account.Name)
		if _, inChat := a.screen.(*chat); !inChat && e.unread > 0 {
			word := "nya"
			if e.unread == 1 {
				word = "ny"
			}
			dot := styleGood.Render(fmt.Sprintf("● %d", e.unread))
			rights = append(rights, dot+styleGood.Render(" "+word+" i chatten")+"  "+name, dot+"  "+name, dot)
		}
		rights = append(rights, name)
	}
	right, gap := "", 0
	for _, r := range rights {
		if g := e.width - lipgloss.Width(left) - lipgloss.Width(r); g >= 1 {
			right, gap = r, g
			break
		}
	}
	header := left + strings.Repeat(" ", gap) + right
	rule := styleDim.Render(strings.Repeat("─", e.width))

	body := clip(a.screen.view(), e.width, e.bodyHeight())
	body += strings.Repeat("\n", e.bodyHeight()-lipgloss.Height(body))

	return clip(header, e.width, 1) + "\n" + rule + "\n" + body + "\n" + clip(a.screen.hints(), e.width, 1)
}

// hint formaterar en tangent och vad den gör, för fotraden.
func hint(key, what string) string {
	return styleKey.Render(key) + " " + styleDim.Render(what)
}

func hintLine(hints ...string) string { return strings.Join(hints, styleDim.Render(" · ")) }
