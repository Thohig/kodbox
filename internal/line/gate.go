package line

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"kodbox/internal/door"
)

// gate står mellan användarens tangentbord och det som läser från det.
// Oftast är det Kodbox eget gränssnitt. När en door körs går
// inmatningen till den i stället, och gränssnittet får vänta.
type gate struct {
	chunks chan []byte
	failed chan struct{} // stängs när terminalen inte går att läsa längre
	stop   chan struct{}

	mu   sync.Mutex
	err  error
	rest []byte        // det som blev över från förra läsningen
	door bool          // en door har terminalen
	wake chan struct{} // stängs när en door tar över
}

func newGate(r io.Reader) *gate {
	g := &gate{chunks: make(chan []byte), failed: make(chan struct{}), stop: make(chan struct{}), wake: make(chan struct{})}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				select {
				case g.chunks <- append([]byte(nil), buf[:n]...):
				case <-g.stop:
					return
				}
			}
			if err != nil {
				g.mu.Lock()
				g.err = err
				g.mu.Unlock()
				close(g.failed)
				return
			}
		}
	}()
	return g
}

func (g *gate) close() { close(g.stop) }

// Read är gränssnittets läsning. Medan en door har terminalen kommer
// inget hit. Då svarar Read tomt med korta mellanrum, så att
// gränssnittet hinner märka att det ska sluta läsa.
func (g *gate) Read(p []byte) (int, error) {
	g.mu.Lock()
	door, wake := g.door, g.wake
	g.mu.Unlock()
	if door {
		time.Sleep(10 * time.Millisecond)
		return 0, nil
	}
	return g.read(p, wake, nil)
}

func (g *gate) read(p []byte, wake <-chan struct{}, done <-chan struct{}) (int, error) {
	g.mu.Lock()
	if len(g.rest) > 0 {
		n := copy(p, g.rest)
		g.rest = g.rest[n:]
		g.mu.Unlock()
		return n, nil
	}
	g.mu.Unlock()
	select {
	case chunk := <-g.chunks:
		n := copy(p, chunk)
		g.mu.Lock()
		g.rest = chunk[n:]
		g.mu.Unlock()
		return n, nil
	case <-wake:
		return 0, nil
	case <-done:
		return 0, io.EOF
	case <-g.failed:
		g.mu.Lock()
		defer g.mu.Unlock()
		return 0, g.err
	}
}

func (g *gate) enter() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.door {
		g.door = true
		close(g.wake)
	}
}

func (g *gate) leave() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.door {
		g.door = false
		g.wake = make(chan struct{})
	}
}

// doorInput är inmatningen så som en door ser den. Den tar slut när
// dörren ska stängas.
type doorInput struct {
	g   *gate
	ctx context.Context
}

func (d doorInput) Read(p []byte) (int, error) {
	if d.ctx.Err() != nil {
		return 0, io.EOF
	}
	return d.g.read(p, nil, d.ctx.Done())
}

// doorRun är en door som Bubble Tea lämnar över terminalen till.
type doorRun struct {
	s       *session
	ctx     context.Context
	program door.Program
	who     door.Caller
	size    door.Window
	out     io.Writer
}

func (d *doorRun) SetStdin(io.Reader)    {}
func (d *doorRun) SetStderr(io.Writer)   {}
func (d *doorRun) SetStdout(w io.Writer) { d.out = w }

func (d *doorRun) Run() (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("dörren kraschade: %v", p)
		}
	}()
	term := "xterm"
	for _, kv := range d.s.term.Environ() {
		if len(kv) > 5 && kv[:5] == "TERM=" {
			term = kv[5:]
		}
	}
	io.WriteString(d.out, "\x1b[2J\x1b[H")
	return d.program.Run(d.ctx, d.who, door.Terminal{
		In: doorInput{d.s.gate, d.ctx}, Out: d.out, Term: term, Size: d.size, Resize: d.s.doorResize,
	})
}

// door ger gränssnittet ett kommando som lämnar över terminalen till
// programmet och tar tillbaka den när det är klart. Behörigheten har
// gränssnittet redan kontrollerat i core.
func (r *session) door(p door.Program, who door.Caller, size door.Window, done func(error) tea.Msg) tea.Cmd {
	r.mu.Lock()
	if r.doorCancel != nil || r.ctx == nil {
		r.mu.Unlock()
		return func() tea.Msg { return done(errors.New("en door är redan igång")) }
	}
	ctx, cancel := context.WithCancel(r.ctx)
	r.doorCancel = cancel
	r.doorResize = make(chan door.Window, 1)
	r.mu.Unlock()

	r.gate.enter()
	return tea.Exec(&doorRun{s: r, ctx: ctx, program: p, who: who, size: size}, func(err error) tea.Msg {
		cancel()
		r.gate.leave()
		r.mu.Lock()
		r.doorCancel = nil
		latest := r.window
		r.mu.Unlock()
		// Fönstret kan ha ändrats medan dörren var öppen.
		go r.program.Send(tea.WindowSizeMsg{Width: latest.Width, Height: latest.Height})
		if errors.Is(err, context.Canceled) {
			err = nil
		}
		return done(err)
	})
}

// inDoor säger om en door har terminalen. Då tar gränssnittet inte emot
// något, och det som skickas dit skulle bara bli stående.
func (r *session) inDoor() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.doorCancel != nil
}

// resize tar emot en ny fönsterstorlek.
func (r *session) resize(w Window) {
	r.mu.Lock()
	r.window = w
	inDoor, ch := r.doorCancel != nil, r.doorResize
	r.mu.Unlock()
	if !inDoor {
		r.program.Send(tea.WindowSizeMsg{Width: w.Width, Height: w.Height})
		return
	}
	// Bara den senaste storleken är intressant.
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- door.Window{Width: w.Width, Height: w.Height}:
	default:
	}
}

// closeDoor stänger en öppen door, om det finns någon.
func (r *session) closeDoor() {
	r.mu.Lock()
	cancel := r.doorCancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
