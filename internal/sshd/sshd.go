// Package sshd är SSH-servern. Den släpper in alla nycklar men ger dem
// bara en sak: en terminal som lämnas vidare till Kodbox. Det finns inget
// skal, ingen exec och ingen port forwarding. Två undantag släpps
// igenom, och båda lämnas till Kodbox som avgör vad kontot får: git
// mot ett projekt, och sftp mot filarkivet. Sftp-klienten når aldrig
// serverns egna filer.
//
// Vad som händer med terminalen bestämmer den som skapar servern:
// "kodbox serve" kör Kodbox direkt, "kodbox gateway" kopplar terminalen
// vidare till programmet bakom växeln.
package sshd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"charm.land/ssh"
	"charm.land/wish/v2"
	gossh "golang.org/x/crypto/ssh"

	"kodbox/internal/config"
	"kodbox/internal/limits"
	"kodbox/internal/line"
)

// Handler tar hand om en uppringd terminal tills sessionen är slut.
type Handler func(line.Terminal)

// GitHandler kör en hämtning eller push från en git-klient och ger
// slutkoden. Nil betyder att git inte erbjuds.
type GitHandler func(line.GitCall) int

// FileHandler kör en sftp-anslutning mot filarkivet och ger slutkoden.
// Nil betyder att sftp inte erbjuds.
type FileHandler func(line.FileCall) int

type Server struct {
	cfg    config.Config
	ssh    *ssh.Server
	log    *slog.Logger
	handle Handler
	git    GitHandler
	files  FileHandler

	connRate  *limits.Rate  // nya anslutningar per IP
	connTotal *limits.Slots // samtidiga anslutningar totalt
}

func New(cfg config.Config, log *slog.Logger, handle Handler, git GitHandler, files FileHandler) (*Server, error) {
	l := cfg.Limits
	s := &Server{
		cfg: cfg, log: log, handle: handle, git: git, files: files,
		connRate:  limits.NewRate(l.ConnectionsPerIPPerMinute, time.Minute),
		connTotal: limits.NewSlots(l.MaxSessions + l.GuestsTotal + 20),
	}
	srv, err := wish.NewServer(
		wish.WithHostKeyPath(cfg.HostKeyPath()), // skapas om den saknas
		wish.WithVersion("Kodbox"),
		wish.WithIdleTimeout(l.IdleTimeout()),
		// Alla nycklar godkänns här. Vilket konto nyckeln hör till, om
		// något, avgörs av Kodbox. Lösenord och andra inloggningssätt
		// erbjuds inte alls.
		wish.WithPublicKeyAuth(func(ssh.Context, ssh.PublicKey) bool { return true }),
	)
	if err != nil {
		return nil, err
	}
	srv.Handler = s.session
	srv.HandshakeTimeout = 20 * time.Second
	// Bara ett interaktivt skal-anrop släpps igenom, och det hamnar hos
	// Kodbox. "exec" (ssh kodbox kommando, scp) nekas, med ett enda
	// undantag: de två kommandon som git clone och git push använder.
	// Inte heller de körs som de står. Kodbox slår upp projektet,
	// kontrollerar behörigheten och startar git själv.
	srv.SessionRequestCallback = func(sess ssh.Session, requestType string) bool {
		if requestType == "exec" && s.git != nil {
			_, _, ok := line.ParseGit(sess.Command())
			return ok
		}
		if requestType == "subsystem" {
			return s.files != nil && sess.Subsystem() == "sftp"
		}
		return requestType == "shell"
	}
	// Det enda undersystemet är sftp, och bara när filarkivet är
	// påslaget. Det är inte operativsystemets sftp: klienten ser bara
	// filarkivets areor, se line.SFTP.
	if files != nil {
		srv.SubsystemHandlers = map[string]ssh.SubsystemHandler{"sftp": s.sftp}
	}
	// Övrigt är avstängt redan i biblioteket: utan forwarding-callbacks
	// och RequestHandlers nekas all port forwarding. Testerna i
	// sshd_test.go håller koll på det.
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

// Shutdown slutar ta emot nya anslutningar och väntar på de pågående
// tills tiden är ute. Close stänger allt direkt.
func (s *Server) Shutdown(ctx context.Context) error { return s.ssh.Shutdown(ctx) }
func (s *Server) Close() error                       { return s.ssh.Close() }

// session körs för varje SSH-session och är den enda vägen in.
func (s *Server) session(sess ssh.Session) {
	pty, windowChanges, hasPty := sess.Pty()
	switch {
	case sess.PublicKey() == nil:
		refuse(sess, "Kodbox kräver inloggning med SSH-nyckel.")
		return
	case len(sess.Command()) > 0:
		service, project, ok := line.ParseGit(sess.Command())
		if !ok || s.git == nil || hasPty {
			refuse(sess, "Kodbox kör inga kommandon.")
			return
		}
		sess.Exit(s.git(line.GitCall{
			Key: sess.PublicKey(), Client: clientKey(sess.RemoteAddr()),
			Service: service, Project: project,
			Stdin: sess, Stdout: sess, Stderr: sess.Stderr(), Context: sess.Context(),
		}))
		return
	case !hasPty:
		refuse(sess, "Kodbox behöver en terminal. Anslut utan -T.")
		return
	}
	s.handle(&terminal{Session: sess, pty: pty, changes: forwardWindows(sess.Context(), windowChanges)})
	sess.Exit(0)
}

// sftp körs för en klient som har bett om undersystemet sftp.
func (s *Server) sftp(sess ssh.Session) {
	if sess.PublicKey() == nil {
		sess.Exit(1)
		return
	}
	sess.Exit(s.files(line.FileCall{
		Key: sess.PublicKey(), Client: clientKey(sess.RemoteAddr()),
		In: sess, Out: sess, Close: func() { sess.Close() }, Context: sess.Context(),
	}))
}

func refuse(sess ssh.Session, text string) {
	fmt.Fprintln(sess, text)
	sess.Exit(1)
}

// terminal gör en SSH-session till en line.Terminal.
type terminal struct {
	ssh.Session
	pty     ssh.Pty
	changes <-chan line.Window
}

func (t *terminal) Key() gossh.PublicKey { return t.Session.PublicKey() }
func (t *terminal) ClientKey() string    { return clientKey(t.Session.RemoteAddr()) }
func (t *terminal) Environ() []string    { return append(t.Session.Environ(), "TERM="+t.pty.Term) }
func (t *terminal) Window() line.Window {
	return line.Window{Width: t.pty.Window.Width, Height: t.pty.Window.Height}
}
func (t *terminal) WindowChanges() <-chan line.Window { return t.changes }
func (t *terminal) Resume() []byte                    { return nil }
func (t *terminal) Context() context.Context          { return t.Session.Context() }

// forwardWindows gör om SSH-bibliotekets fönsterändringar till våra.
func forwardWindows(ctx context.Context, in <-chan ssh.Window) <-chan line.Window {
	out := make(chan line.Window)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case w := <-in:
				select {
				case out <- line.Window{Width: w.Width, Height: w.Height}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}
