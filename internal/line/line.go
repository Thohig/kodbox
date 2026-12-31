// Package line kör Kodbox för en uppringd terminal: inloggning med
// nyckeln, kodskärm för okända nycklar, gränssnittet och avskedet.
//
// Paketet vet inte hur terminalen är ansluten. Den kan vara en
// SSH-session i samma program (kodbox serve) eller komma genom växeln
// (kodbox gateway + kodbox backend). Därför är det samma kod, samma
// gränser och samma behörighetskontroll i båda fallen.
package line

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"

	"kodbox/internal/box"
	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/door"
	"kodbox/internal/edit"
	"kodbox/internal/files"
	"kodbox/internal/ghwatch"
	"kodbox/internal/github"
	"kodbox/internal/hub"
	"kodbox/internal/limits"
	"kodbox/internal/mail"
	"kodbox/internal/ormtornet"
	"kodbox/internal/party"
	"kodbox/internal/repo"
	"kodbox/internal/sysinfo"
	"kodbox/internal/ui"
	"kodbox/internal/weather"
)

type Window struct{ Width, Height int }

// Terminal är en uppringd terminal vars nyckel redan är kontrollerad
// av SSH-servern.
type Terminal interface {
	io.Reader // det användaren skriver
	io.Writer // det som ritas på användarens skärm

	Key() ssh.PublicKey
	ClientKey() string // det gränser räknas per: IP-adressen eller nätet
	Environ() []string // klientens miljö, med TERM
	Window() Window    // fönstrets storlek vid start
	WindowChanges() <-chan Window
	Resume() []byte           // platsen i programmet före en omstart, se Serve
	Context() context.Context // avbryts när klienten försvinner
	Close() error             // bryter anslutningen direkt
}

// RestartNotice visas när sessionerna bryts för att programmet stängs.
const RestartNotice = "Linjen bröts: Kodbox startas om. Välkommen tillbaka om en stund!"

type Server struct {
	cfg  config.Config
	core *core.Core
	hub  *hub.Hub
	log  *slog.Logger

	repos *repo.Store
	docs  *edit.Rooms

	// Doors är programmen som går att starta inifrån Kodbox. Sätts
	// innan servern börjar ta emot samtal. Tom lista: inget visas.
	Doors   *door.Registry
	GitHub  *github.Client    // satt när GitHub-kopplingen är påslagen på servern
	Mail    *mail.Client      // satt när e-post är påslaget på servern
	Boxes   *box.Runner       // satt när servern kör kod i containrar
	Files   *files.Store      // satt när filarkivet är påslaget på servern
	Tower   *ormtornet.Client // satt när spelet Ormtornet är påslaget på servern
	Weather *weather.Client   // satt när väderrutan är påslagen på servern

	// PartyPace är hur länge rösterna i den gemensamma vandringen samlas
	// in. Tomt är det vanliga.
	PartyPace party.Pace
	partyOnce sync.Once
	party     *party.Manager // nil utan Ormtornet

	server *sysinfo.Reader

	guestsTotal *limits.Slots // gäster på kodskärmen totalt
	guestsPerIP *limits.Slots
	codeRate    *limits.Rate // kodförsök per IP

	gitPerAccount *limits.Slots // samtidiga hämtningar och pushar per konto
	gitTotal      *limits.Slots

	filesPerAccount *limits.Slots // samtidiga sftp-anslutningar per konto
	filesTotal      *limits.Slots

	stopping context.Context // avbryts när programmet stängs
	stop     context.CancelFunc

	background sync.WaitGroup // det som pågår utan någon inringd

	mu       sync.Mutex
	sessions map[*session]struct{}
	closing  bool
}

func New(cfg config.Config, c *core.Core, h *hub.Hub, repos *repo.Store, docs *edit.Rooms, log *slog.Logger) *Server {
	l := cfg.Limits
	stopping, stop := context.WithCancel(context.Background())
	return &Server{
		gitPerAccount: limits.NewSlots(2), gitTotal: limits.NewSlots(8),
		filesPerAccount: limits.NewSlots(2), filesTotal: limits.NewSlots(8),
		stopping: stopping, stop: stop,
		cfg: cfg, core: c, hub: h, log: log,
		repos: repos, server: sysinfo.NewReader(cfg.DataDir), docs: docs,
		guestsTotal: limits.NewSlots(l.GuestsTotal),
		guestsPerIP: limits.NewSlots(l.GuestsPerIP),
		codeRate:    limits.NewRate(l.CodeAttemptsPerIPPerHour, time.Hour),
		sessions:    map[*session]struct{}{},
	}
}

// Serve kör Kodbox för terminalen tills användaren lägger på eller linjen
// bryts, och skriver avskedet. restarting är sant om sessionen avslutades
// för att programmet stängs (Shutdown). Då har inget avsked skrivits, och
// den som anropar avgör vad användaren ska få se. position är då var i
// programmet sessionen stod. Ges den till nästa Serve genom
// Terminal.Resume kommer användaren tillbaka dit.
func (s *Server) Serve(t Terminal) (restarting bool, position []byte) {
	key, ip := t.Key(), t.ClientKey()
	window := t.Window()
	if window.Width <= 0 || window.Height <= 0 {
		// En klient utan eget fönster (till exempel ssh -tt med
		// omdirigerad inmatning) uppger 0x0. Räkna med en vanlig terminal.
		window = Window{80, 24}
	}
	conn := ui.Conn{Key: key, IP: ip, Width: window.Width, Height: window.Height, Resume: t.Resume()}
	run := &session{srv: s, term: t, window: window}
	conn.Door = run.door

	account, err := s.core.Login(key)
	switch {
	case err == nil:
		client, err := s.hub.Join(account, core.Fingerprint(key))
		if err != nil {
			say(t, capitalize(err.Error())+".")
			return false, nil
		}
		conn.Account, conn.Client = &account, client
		run.client = client
	case errors.Is(err, core.ErrUnknownKey):
		if !s.guestsPerIP.Acquire(ip) {
			say(t, "För många oregistrerade anslutningar från din adress.")
			return false, nil
		}
		defer s.guestsPerIP.Release(ip)
		if !s.guestsTotal.Acquire("alla") {
			say(t, "Det är fullt i väntrummet. Försök igen om en stund.")
			return false, nil
		}
		run.leaveGuests = sync.OnceFunc(func() { s.guestsTotal.Release("alla") })
		defer run.leaveGuests()
		conn.Join = run.join
	case errors.Is(err, core.ErrDisabled):
		say(t, "Kontot är avstängt.")
		return false, nil
	default:
		s.log.Error("inloggning", "fel", err)
		say(t, "Tekniskt fel. Försök igen senare.")
		return false, nil
	}

	name := "gäst"
	if conn.Account != nil {
		name = conn.Account.Name
	}
	s.log.Info("uppkopplad", "konto", name, "ip", ip)
	farewell, position := run.run(ui.New(s.deps(), conn))
	s.log.Info("nedkopplad", "konto", name, "ip", ip)

	if run.restarting.Load() {
		return true, position
	}
	if farewell != "" {
		say(t, farewell)
	}
	say(t, "NO CARRIER")
	return false, nil
}

// WatchGitHub börjar bevaka projektens arkiv på GitHub, tills Shutdown.
// Gör inget om kopplingen inte är påslagen.
func (s *Server) WatchGitHub(every time.Duration) {
	if s.GitHub == nil {
		return
	}
	w := &ghwatch.Watcher{Core: s.core, Repos: s.repos, GitHub: s.GitHub, MaxBytes: int64(s.cfg.Limits.ProjectMaxMB) << 20, Log: s.log}
	s.background.Go(func() { w.Run(s.stopping, every) })
}

// startParty gör den gemensamma vandringen i chatten möjlig, om spelet är
// påslaget.
func (s *Server) startParty() {
	if s.Tower == nil {
		return
	}
	s.party = party.New(s.Tower, s.PartyPace, func(channelID, starterID int64) {
		if audience, err := s.core.ChannelAudience(starterID, channelID); err == nil {
			s.hub.Party(channelID, audience)
		}
	}, func(starterID, channelID int64, body, detail string) {
		if _, err := s.core.TowerLine(starterID, channelID, body, detail); err != nil {
			s.log.Warn("raden om vandringen gick inte att skriva", "fel", err)
		}
	})
}

func (s *Server) deps() ui.Deps {
	s.partyOnce.Do(s.startParty)
	return ui.Deps{Core: s.core, Hub: s.hub, Limits: s.cfg.Limits, CodeRate: s.codeRate,
		Repos: s.repos, Docs: s.docs, Doors: s.Doors, GitHub: s.GitHub, Mail: s.Mail, Boxes: s.Boxes, Files: s.Files, Tower: s.Tower, Party: s.party, Weather: s.Weather, FileLimits: s.cfg.Files.WithDefaults(), MaxProjectBytes: int64(s.cfg.Limits.ProjectMaxMB) << 20, Host: s.cfg.Host, Server: s.server.Get}
}

// Shutdown avslutar alla pågående sessioner, även gästernas, och väntar
// tills de är klara eller tiden är ute. Nya sessioner avslutas direkt.
func (s *Server) Shutdown(ctx context.Context) {
	s.stop()
	defer func() {
		done := make(chan struct{})
		go func() { s.background.Wait(); close(done) }()
		select {
		case <-done:
		case <-ctx.Done():
		}
	}()
	s.partyOnce.Do(func() {})
	s.party.Close()
	s.mu.Lock()
	s.closing = true
	for run := range s.sessions {
		go run.end("", true)
	}
	s.mu.Unlock()

	for {
		s.mu.Lock()
		left := len(s.sessions)
		s.mu.Unlock()
		if left == 0 || ctx.Err() != nil {
			// Alla har lämnat sina dokument. Det som inte är sparat
			// skrivs som utkast och finns kvar efter omstarten.
			s.docs.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// say skriver en rad på terminalen, utanför gränssnittet.
func say(t Terminal, text string) { fmt.Fprintln(t, text) }

func capitalize(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// ProjectFiles är det som ligger på disk för ett projekt: Git-arkivet
// och editorns utkast. Tas projektet bort försvinner båda.
type ProjectFiles struct {
	*repo.Store
	Docs *edit.Rooms
}

func (p ProjectFiles) Delete(projectID int64) error {
	p.Docs.DropProject(projectID)
	return p.Store.Delete(projectID)
}
