// Package sshd är SSH-servern. Den släpper in alla nycklar men ger dem
// bara en sak: Kodbox eget terminalprogram. Det finns inget skal, ingen
// exec, ingen SFTP och ingen port forwarding.
package sshd

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"charm.land/wish/v2"
	"charm.land/wish/v2/bubbletea"

	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/hub"
	"kodbox/internal/limits"
	"kodbox/internal/ui"
)

type Server struct {
	cfg  config.Config
	core *core.Core
	hub  *hub.Hub
	ssh  *ssh.Server
	log  *slog.Logger

	connRate    *limits.Rate  // nya anslutningar per IP
	connTotal   *limits.Slots // samtidiga anslutningar totalt
	guestsTotal *limits.Slots // gäster på kodskärmen totalt
	guestsPerIP *limits.Slots
	codeRate    *limits.Rate // kodförsök per IP
}

func New(cfg config.Config, c *core.Core, h *hub.Hub, log *slog.Logger) (*Server, error) {
	l := cfg.Limits
	s := &Server{
		cfg: cfg, core: c, hub: h, log: log,
		connRate:    limits.NewRate(l.ConnectionsPerIPPerMinute, time.Minute),
		connTotal:   limits.NewSlots(l.MaxSessions + l.GuestsTotal + 20),
		guestsTotal: limits.NewSlots(l.GuestsTotal),
		guestsPerIP: limits.NewSlots(l.GuestsPerIP),
		codeRate:    limits.NewRate(l.CodeAttemptsPerIPPerHour, time.Hour),
	}
	srv, err := wish.NewServer(
		wish.WithHostKeyPath(cfg.HostKeyPath()), // skapas om den saknas
		wish.WithVersion("Kodbox"),
		wish.WithIdleTimeout(l.IdleTimeout()),
		// Alla nycklar godkänns här. Vilket konto nyckeln hör till, om
		// något, avgörs i handle. Lösenord och andra inloggningssätt
		// erbjuds inte alls.
		wish.WithPublicKeyAuth(func(ssh.Context, ssh.PublicKey) bool { return true }),
	)
	if err != nil {
		return nil, err
	}
	srv.Handler = s.handle
	srv.HandshakeTimeout = 20 * time.Second
	// Bara ett interaktivt skal-anrop släpps igenom, och det hamnar i
	// vårt program. "exec" (ssh kodbox kommando, scp) nekas.
	srv.SessionRequestCallback = func(_ ssh.Session, requestType string) bool {
		return requestType == "shell"
	}
	// Övrigt är avstängt redan i biblioteket: utan SubsystemHandlers finns
	// ingen SFTP, och utan forwarding-callbacks och RequestHandlers nekas
	// all port forwarding. Testerna i sshd_test.go håller koll på det.
	s.ssh = srv
	return s, nil
}

// ListenAndServe lyssnar på adressen i konfigen tills Shutdown anropas.
func (s *Server) ListenAndServe() error {
	l, err := net.Listen("tcp", s.cfg.Listen)
	if err != nil {
		return err
	}
	return s.Serve(l)
}

func (s *Server) Serve(l net.Listener) error {
	err := s.ssh.Serve(&limitListener{Listener: l, perIP: s.connRate, total: s.connTotal})
	if errors.Is(err, ssh.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown bryter alla sessioner med ett meddelande och stänger servern.
func (s *Server) Shutdown(ctx context.Context) error {
	s.hub.Shutdown("Linjen bröts: Kodbox startas om. Välkommen tillbaka om en stund!")
	return s.ssh.Shutdown(ctx)
}

// handle körs för varje session och är den enda vägen in.
func (s *Server) handle(sess ssh.Session) {
	key := sess.PublicKey()
	pty, windowChanges, hasPty := sess.Pty()
	switch {
	case key == nil:
		refuse(sess, "Kodbox kräver inloggning med SSH-nyckel.")
		return
	case len(sess.Command()) > 0:
		refuse(sess, "Kodbox kör inga kommandon.")
		return
	case !hasPty:
		refuse(sess, "Kodbox behöver en terminal. Anslut utan -T.")
		return
	}

	// En klient utan eget fönster (till exempel ssh -tt med omdirigerad
	// inmatning) uppger storleken 0x0. Räkna då med en vanlig terminal.
	width, height := pty.Window.Width, pty.Window.Height
	if width <= 0 || height <= 0 {
		width, height = 80, 24
	}
	ip := clientKey(sess.RemoteAddr())
	conn := ui.Conn{Key: key, IP: ip, Width: width, Height: height}
	run := &session{srv: s, sess: sess, width: width, height: height}

	account, err := s.core.Login(key)
	switch {
	case err == nil:
		client, err := s.hub.Join(account, core.Fingerprint(key))
		if err != nil {
			refuse(sess, capitalize(err.Error())+".")
			return
		}
		conn.Account, conn.Client = &account, client
		run.client = client
	case errors.Is(err, core.ErrUnknownKey):
		if !s.guestsPerIP.Acquire(ip) {
			refuse(sess, "För många oregistrerade anslutningar från din adress.")
			return
		}
		defer s.guestsPerIP.Release(ip)
		if !s.guestsTotal.Acquire("alla") {
			refuse(sess, "Det är fullt i väntrummet. Försök igen om en stund.")
			return
		}
		run.leaveGuests = sync.OnceFunc(func() { s.guestsTotal.Release("alla") })
		defer run.leaveGuests()
		conn.Join = run.join
	case errors.Is(err, core.ErrDisabled):
		refuse(sess, "Kontot är avstängt.")
		return
	default:
		s.log.Error("inloggning", "fel", err)
		refuse(sess, "Tekniskt fel. Försök igen senare.")
		return
	}

	name := "gäst"
	if conn.Account != nil {
		name = conn.Account.Name
	}
	s.log.Info("uppkopplad", "konto", name, "ip", ip)
	farewell := run.run(ui.New(ui.Deps{Core: s.core, Hub: s.hub, Limits: s.cfg.Limits, CodeRate: s.codeRate}, conn), windowChanges)
	s.log.Info("nedkopplad", "konto", name, "ip", ip)

	if farewell != "" {
		wish.Println(sess, farewell)
	}
	wish.Println(sess, "NO CARRIER")
	sess.Exit(0)
}

func refuse(sess ssh.Session, text string) {
	wish.Println(sess, text)
	sess.Exit(1)
}

func capitalize(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// session kör gränssnittet för en anslutning.
type session struct {
	srv     *Server
	sess    ssh.Session
	program *tea.Program
	ctx     context.Context
	width   int // fönstrets storlek vid start
	height  int

	mu          sync.Mutex
	client      *hub.Client // nil så länge anslutningen är en gäst
	guestTimer  *time.Timer // bryter en gäst som dröjer för länge
	leaveGuests func()      // lämnar platsen i väntrummet
}

// run kör programmet tills användaren lägger på eller linjen bryts, och
// ger tillbaka avskedet som ska skrivas ut.
func (r *session) run(app ui.App, windowChanges <-chan ssh.Window) string {
	ctx, cancel := context.WithCancel(r.sess.Context())
	defer cancel()
	r.ctx = ctx
	opts := append(bubbletea.MakeOptions(r.sess), tea.WithWindowSize(r.width, r.height))
	r.program = tea.NewProgram(app, opts...)

	go func() {
		for {
			select {
			case <-ctx.Done():
				r.program.Quit()
				return
			case w := <-windowChanges:
				if w.Width <= 0 || w.Height <= 0 {
					continue
				}
				r.program.Send(tea.WindowSizeMsg{Width: w.Width, Height: w.Height})
			}
		}
	}()

	r.mu.Lock()
	if r.client != nil {
		go r.pump(r.client)
	} else {
		r.guestTimer = time.AfterFunc(r.srv.cfg.Limits.GuestTimeout(), func() {
			r.hangUp("Tiden på kodskärmen gick ut.")
		})
		defer r.guestTimer.Stop()
	}
	r.mu.Unlock()

	final, err := r.program.Run()
	r.program.Kill() // återställer terminalen om programmet kraschade

	r.mu.Lock()
	client := r.client
	r.mu.Unlock()
	if client != nil {
		r.srv.hub.Leave(client)
	}
	if err != nil && !errors.Is(err, tea.ErrProgramKilled) {
		r.srv.log.Error("gränssnittet avslutades med fel", "fel", err)
	}
	if app, ok := final.(ui.App); ok {
		app.Close()
		return app.Farewell()
	}
	return ""
}

// join gör en gäst till en inloggad session. Anropas av gränssnittet när
// kontot har skapats eller nyckeln lagts till.
func (r *session) join(account core.Account) (*hub.Client, error) {
	client, err := r.srv.hub.Join(account, core.Fingerprint(r.sess.PublicKey()))
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.client = client
	r.guestTimer.Stop()
	r.mu.Unlock()
	r.leaveGuests()
	r.srv.log.Info("nytt konto eller ny nyckel", "konto", account.Name)
	go r.pump(client)
	return client, nil
}

// pump för över händelser från hubben till programmet. Send kan bli
// stående om klienten inte tar emot, men då fylls bara den här sessionens
// kö och hubben kopplar ner den. Ingen annan påverkas.
func (r *session) pump(client *hub.Client) {
	for {
		select {
		case event := <-client.Events:
			r.program.Send(event)
		case <-client.Done():
			r.hangUp(client.Reason())
			return
		case <-r.ctx.Done():
			return
		}
	}
}

// hangUp ber programmet avsluta snyggt med en förklaring. Svarar inte
// klienten inom ett par sekunder stängs anslutningen ändå.
func (r *session) hangUp(reason string) {
	go r.program.Send(ui.KickMsg{Reason: reason})
	select {
	case <-time.After(3 * time.Second):
		r.program.Kill()
		r.sess.Close()
	case <-r.ctx.Done():
	}
}
