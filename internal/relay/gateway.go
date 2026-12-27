package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"kodbox/internal/line"
)

// Gateway är växeln. Den kopplar varje uppringd terminal till programmet
// bakom och håller linjen medan programmet startas om.
type Gateway struct {
	socket string
	wait   time.Duration // hur länge linjen hålls medan programmet är borta
	log    *slog.Logger
}

func NewGateway(socket string, wait time.Duration, log *slog.Logger) *Gateway {
	return &Gateway{socket: socket, wait: wait, log: log}
}

// restoreTerminal återställer det gränssnittet har ställt om: lämnar
// alternativskärmen, visar markören och stänger av specialläges för
// tangentbord och inklistring. Behövs när programmet bakom försvann
// utan att hinna städa efter sig, och skadar inte annars.
const restoreTerminal = "\x1b[>4m\x1b[<u\x1b[?1049l\x1b[?25h\x1b[?2004l\x1b[0m\r"

// stuckAfter är hur länge en klient får låta bli att ta emot innan
// växeln ger upp om den.
const stuckAfter = 30 * time.Second

// Serve kopplar terminalen till programmet bakom tills sessionen är slut.
// Försvinner programmet kopplas terminalen in igen när det är tillbaka.
func (g *Gateway) Serve(t line.Terminal) {
	// En enda läsare tar emot det användaren skriver under hela samtalet,
	// oavsett hur många gånger programmet bakom byts ut.
	input := make(chan []byte)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := t.Read(buf)
			if n > 0 {
				select {
				case input <- append([]byte(nil), buf[:n]...):
				case <-t.Context().Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	size := t.Window()
	var resume []byte // var i programmet sessionen stod när det stängdes
	for first := true; ; first = false {
		conn := g.connect(t, input, &size, resume, first)
		if conn == nil {
			return
		}
		var ended bool
		ended, resume = g.relay(t, conn, input, &size)
		conn.Close()
		if ended {
			return
		}
		g.log.Info("programmet bakom växeln försvann, håller linjen", "klient", t.ClientKey())
		io.WriteString(t, restoreTerminal+"Ett ögonblick, Kodbox uppdateras ...\n")
	}
}

// connect ringer upp programmet bakom och presenterar terminalen. Svarar
// det inte görs nya försök tills tiden är ute. Det användaren skriver
// under tiden kastas, så att det inte hamnar i fel meny efteråt.
func (g *Gateway) connect(t line.Terminal, input <-chan []byte, size *line.Window, resume []byte, first bool) net.Conn {
	deadline := time.Now().Add(g.wait)
	retry := time.NewTicker(250 * time.Millisecond)
	defer retry.Stop()
	told := !first // vid en omstart har användaren redan fått besked
	for {
		if conn, err := net.DialTimeout("unix", g.socket, time.Second); err == nil {
			if g.greet(conn, t, *size, resume) == nil {
				return conn
			}
			conn.Close()
		}
		if !told {
			told = true
			io.WriteString(t, "Ett ögonblick, Kodbox startar ...\n")
		}
		if time.Now().After(deadline) {
			fmt.Fprintln(t, "Kodbox svarar inte just nu. Försök igen om en stund.")
			fmt.Fprintln(t, "NO CARRIER")
			return nil
		}
		// Vänta till nästa försök.
		for waiting := true; waiting; {
			select {
			case <-retry.C:
				waiting = false
			case <-input:
			case w := <-t.WindowChanges():
				*size = w
			case <-t.Context().Done():
				return nil
			}
		}
	}
}

// Git kopplar en git-klient till programmet bakom och ger slutkoden.
// Här hålls ingen linje: startas programmet om mitt i en hämtning eller
// push avbryts den, och klienten får försöka igen.
func (g *Gateway) Git(call line.GitCall) int {
	return g.streams(call.Context, hello{
		Key:    strings.TrimSpace(string(ssh.MarshalAuthorizedKey(call.Key))),
		Client: call.Client,
		Git:    &gitHello{Service: call.Service, Project: call.Project},
	}, call.Stdin, call.Stdout, call.Stderr)
}

// SFTP kopplar en sftp-klient till programmet bakom och ger slutkoden.
// Som för git hålls ingen linje över en omstart.
func (g *Gateway) SFTP(call line.FileCall) int {
	return g.streams(call.Context, hello{
		Key:    strings.TrimSpace(string(ssh.MarshalAuthorizedKey(call.Key))),
		Client: call.Client,
		SFTP:   true,
	}, call.In, call.Out, io.Discard)
}

// streams för över en klients strömmar till programmet bakom tills det
// säger att det är klart.
func (g *Gateway) streams(ctx context.Context, who hello, stdin io.Reader, stdout, stderr io.Writer) int {
	conn, err := net.DialTimeout("unix", g.socket, time.Second)
	if err != nil {
		fmt.Fprintln(stderr, "Kodbox: uppdateras just nu. Försök igen om en stund.")
		return 1
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	payload, err := json.Marshal(who)
	if err != nil || writeFrame(conn, frameHello, payload) != nil {
		return 1
	}
	go func() {
		buf := make([]byte, maxFrame/2)
		for {
			n, err := stdin.Read(buf)
			if n > 0 && writeFrame(conn, frameData, buf[:n]) != nil {
				return
			}
			if err != nil {
				writeFrame(conn, frameEOF, nil)
				return
			}
		}
	}()
	for {
		kind, payload, err := readFrame(conn)
		switch {
		case err != nil:
			fmt.Fprintln(stderr, "Kodbox: avbrutet. Försök igen om en stund.")
			return 1
		case kind == frameData:
			if _, err := stdout.Write(payload); err != nil {
				return 1
			}
		case kind == frameErr:
			stderr.Write(payload)
		case kind == frameExit:
			if len(payload) == 1 {
				return int(payload[0])
			}
			return 1
		}
	}
}

func (g *Gateway) greet(conn net.Conn, t line.Terminal, size line.Window, resume []byte) error {
	payload, err := json.Marshal(hello{
		Key:    strings.TrimSpace(string(ssh.MarshalAuthorizedKey(t.Key()))),
		Client: t.ClientKey(),
		Env:    t.Environ(),
		Width:  size.Width,
		Height: size.Height,
		Resume: resume,
	})
	if err != nil {
		return err
	}
	return writeFrame(conn, frameHello, payload)
}

// relay skickar tangenttryckningar till programmet och skärmtext till
// terminalen. Svaret är sant när samtalet är slut: programmet bad växeln
// lägga på, eller klienten försvann. Falskt betyder att programmet
// försvann och att linjen ska hållas. Hann programmet säga var sessionen
// stod följer det med som resume.
func (g *Gateway) relay(t line.Terminal, conn net.Conn, input <-chan []byte, size *line.Window) (ended bool, resume []byte) {
	type result struct {
		ended  bool
		resume []byte
	}
	done := make(chan result, 1)
	go func() {
		for {
			kind, payload, err := readFrame(conn)
			switch {
			case err != nil:
				done <- result{}
				return
			case kind == frameRestart:
				done <- result{resume: payload}
				return
			case kind == frameExit:
				done <- result{ended: true}
				return
			case kind == frameData:
				// En klient som inte tar emot ska inte kunna hålla en
				// linje upptagen hur länge som helst.
				stuck := time.AfterFunc(stuckAfter, func() { t.Close() })
				_, err := t.Write(payload)
				stuck.Stop()
				if err != nil {
					done <- result{ended: true}
					return
				}
			}
		}
	}()

	for {
		select {
		case data := <-input:
			if writeFrame(conn, frameData, data) != nil {
				conn.Close()
				r := <-done
				return r.ended, r.resume
			}
		case w := <-t.WindowChanges():
			*size = w
			if payload, err := json.Marshal(window{w.Width, w.Height}); err == nil {
				writeFrame(conn, frameWindow, payload)
			}
		case r := <-done:
			return r.ended, r.resume
		case <-t.Context().Done():
			return true, nil
		}
	}
}
