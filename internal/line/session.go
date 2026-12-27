package line

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"kodbox/internal/core"
	"kodbox/internal/door"
	"kodbox/internal/hub"
	"kodbox/internal/ui"
)

// session kör gränssnittet för en terminal.
type session struct {
	srv     *Server
	term    Terminal
	window  Window
	program *tea.Program
	ctx     context.Context

	restarting atomic.Bool // avslutas för att programmet stängs

	mu          sync.Mutex
	client      *hub.Client // nil så länge anslutningen är en gäst
	guestTimer  *time.Timer // bryter en gäst som dröjer för länge
	leaveGuests func()      // lämnar platsen i väntrummet

	gate       *gate            // styr vem som får inmatningen
	doorCancel func()           // satt medan en door har terminalen
	doorResize chan door.Window // nya fönsterstorlekar till dörren
}

// run kör programmet tills användaren lägger på eller linjen bryts, och
// ger tillbaka avskedet som ska skrivas ut och var i programmet
// sessionen stod.
func (r *session) run(app ui.App) (farewell string, position []byte) {
	ctx, cancel := context.WithCancel(r.term.Context())
	defer cancel()
	r.gate = newGate(r.term)
	defer r.gate.close()
	r.mu.Lock()
	r.ctx = ctx
	r.mu.Unlock()

	env := r.term.Environ()
	r.program = tea.NewProgram(app,
		tea.WithInput(r.gate),
		tea.WithOutput(r.term),
		tea.WithEnvironment(env),
		// Det finns ingen riktig terminal på serversidan att fråga, så
		// färgerna väljs efter klientens TERM och COLORTERM.
		tea.WithColorProfile(colorprofile.Env(env)),
		tea.WithWindowSize(r.window.Width, r.window.Height),
		// Signaler till servern ska inte avsluta enskilda sessioner på
		// egen hand. Det sköter Shutdown.
		tea.WithoutSignalHandler(),
		tea.WithFilter(func(_ tea.Model, msg tea.Msg) tea.Msg {
			if _, ok := msg.(tea.SuspendMsg); ok {
				return tea.ResumeMsg{} // Ctrl+Z ska inte pausa något
			}
			return msg
		}),
	)

	if !r.srv.add(r) {
		// Programmet håller på att stängas. Platsen från förra
		// omstarten får följa med till nästa försök.
		r.restarting.Store(true)
		return "", r.term.Resume()
	}
	defer r.srv.remove(r)

	go func() {
		for {
			select {
			case <-ctx.Done():
				r.program.Quit()
				return
			case w := <-r.term.WindowChanges():
				if w.Width > 0 && w.Height > 0 {
					r.resize(w)
				}
			}
		}
	}()

	r.mu.Lock()
	if r.client != nil {
		go r.pump(r.client)
	} else {
		r.guestTimer = time.AfterFunc(r.srv.cfg.Limits.GuestTimeout(), func() {
			r.end("Tiden på kodskärmen gick ut.", false)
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
		position = app.Position()
		app.Close()
		return app.Farewell(), position
	}
	return "", nil
}

// join gör en gäst till en inloggad session. Anropas av gränssnittet när
// kontot har skapats eller nyckeln lagts till.
func (r *session) join(account core.Account) (*hub.Client, error) {
	client, err := r.srv.hub.Join(account, core.Fingerprint(r.term.Key()))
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
			if r.inDoor() {
				// Gränssnittet står stilla bakom dörren. Det läser om
				// allt det visar när användaren kommer tillbaka.
				continue
			}
			r.program.Send(event)
		case <-client.Done():
			r.end(client.Reason(), false)
			return
		case <-r.ctx.Done():
			return
		}
	}
}

// end ber programmet avsluta snyggt med en förklaring. Svarar inte
// klienten inom ett par sekunder stängs anslutningen ändå.
func (r *session) end(reason string, restarting bool) {
	if restarting {
		r.restarting.Store(true)
	}
	r.closeDoor()
	go r.program.Send(ui.KickMsg{Reason: reason})
	select {
	case <-time.After(3 * time.Second):
		r.program.Kill()
		r.term.Close()
	case <-r.ctx.Done():
	}
}

func (s *Server) add(r *session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return false
	}
	s.sessions[r] = struct{}{}
	return true
}

func (s *Server) remove(r *session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, r)
}
