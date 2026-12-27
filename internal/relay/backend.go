package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"kodbox/internal/line"
)

// Backend är programmet bakom växeln. Det tar emot terminaler på en
// unix-socket och kör Kodbox för var och en.
type Backend struct {
	lines    *line.Server
	log      *slog.Logger
	listener net.Listener

	mu    sync.Mutex
	conns map[net.Conn]struct{}
}

// ListenBackend börjar lyssna på socketen. En kvarglömd socket från en
// tidigare körning tas bort, men inte om något fortfarande lyssnar på den.
func ListenBackend(path string, lines *line.Server, log *slog.Logger) (*Backend, error) {
	if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
		conn.Close()
		return nil, fmt.Errorf("något lyssnar redan på %s", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// Den som kommer åt socketen kan logga in som vem som helst.
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return &Backend{lines: lines, log: log, listener: l, conns: map[net.Conn]struct{}{}}, nil
}

// Serve tar emot terminaler tills Shutdown anropas.
func (b *Backend) Serve() error {
	for {
		conn, err := b.listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		go b.serve(conn)
	}
}

// Shutdown slutar ta emot nya terminaler och avslutar de pågående
// sessionerna. Växeln får veta att det är en omstart och håller linjerna.
func (b *Backend) Shutdown(ctx context.Context) {
	b.listener.Close()
	b.lines.Shutdown(ctx)
}

// Close stänger allt direkt, utan att avsluta sessionerna snyggt. För
// växeln ser det ut som om programmet kraschade, och den håller linjerna.
func (b *Backend) Close() {
	b.listener.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	for conn := range b.conns {
		conn.Close()
	}
}

func (b *Backend) track(conn net.Conn, add bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if add {
		b.conns[conn] = struct{}{}
	} else {
		delete(b.conns, conn)
	}
}

func (b *Backend) serve(conn net.Conn) {
	defer conn.Close()
	b.track(conn, true)
	defer b.track(conn, false)
	term, err := newRemoteTerm(conn)
	if err != nil {
		b.log.Error("växeln skickade en ogiltig hälsning", "fel", err)
		return
	}
	defer term.stop()
	go term.readLoop()

	if g := term.hello.Git; g != nil {
		exit := b.lines.Git(line.GitCall{
			Key: term.key, Client: term.hello.Client, Service: g.Service, Project: g.Project,
			Stdin: term.input, Stdout: term, Stderr: frameWriter{term, frameErr}, Context: term.ctx,
		})
		conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		term.send(frameExit, []byte{byte(min(exit, 255))})
		return
	}

	if term.hello.SFTP {
		exit := b.lines.SFTP(line.FileCall{
			Key: term.key, Client: term.hello.Client,
			In: term.input, Out: term, Close: term.stop, Context: term.ctx,
		})
		conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		term.send(frameExit, []byte{byte(min(exit, 255))})
		return
	}

	restarting, position := b.lines.Serve(term)

	// Hinner inte växeln ta emot beskedet stängs anslutningen ändå.
	conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if restarting {
		if len(position) > maxFrame {
			position = nil
		}
		term.send(frameRestart, position)
	} else {
		term.send(frameExit, nil)
	}
}

// remoteTerm är en terminal som sitter på andra sidan växeln.
type remoteTerm struct {
	conn    net.Conn
	key     ssh.PublicKey
	hello   hello
	input   *io.PipeReader
	feed    *io.PipeWriter
	changes chan line.Window
	ctx     context.Context
	cancel  context.CancelFunc
	writeMu sync.Mutex
}

func newRemoteTerm(conn net.Conn) (*remoteTerm, error) {
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, payload, err := readFrame(conn)
	conn.SetReadDeadline(time.Time{})
	if err != nil {
		return nil, err
	}
	if kind != frameHello {
		return nil, errors.New("första ramen var ingen hälsning")
	}
	t := &remoteTerm{conn: conn, changes: make(chan line.Window, 1)}
	if err := json.Unmarshal(payload, &t.hello); err != nil {
		return nil, err
	}
	if t.key, _, _, _, err = ssh.ParseAuthorizedKey([]byte(t.hello.Key)); err != nil {
		return nil, err
	}
	t.input, t.feed = io.Pipe()
	t.ctx, t.cancel = context.WithCancel(context.Background())
	return t, nil
}

// readLoop tar emot tangenttryckningar och fönsterändringar tills
// växeln eller klienten försvinner.
func (t *remoteTerm) readLoop() {
	defer t.cancel()
	defer t.feed.Close()
	for {
		kind, payload, err := readFrame(t.conn)
		if err != nil {
			return
		}
		switch kind {
		case frameData:
			if _, err := t.feed.Write(payload); err != nil {
				return
			}
		case frameEOF:
			t.feed.Close()
		case frameWindow:
			var w window
			if json.Unmarshal(payload, &w) != nil {
				continue
			}
			// Bara den senaste storleken är intressant.
			select {
			case <-t.changes:
			default:
			}
			t.changes <- line.Window{Width: w.Width, Height: w.Height}
		}
	}
}

func (t *remoteTerm) stop() {
	t.cancel()
	t.input.Close()
}

func (t *remoteTerm) send(kind byte, payload []byte) error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	return writeFrame(t.conn, kind, payload)
}

func (t *remoteTerm) Read(p []byte) (int, error) { return t.input.Read(p) }

func (t *remoteTerm) Write(p []byte) (int, error) { return frameWriter{t, frameData}.Write(p) }

// frameWriter skriver till växeln som ramar av ett visst slag.
type frameWriter struct {
	t    *remoteTerm
	kind byte
}

func (w frameWriter) Write(p []byte) (int, error) {
	t := w.t
	written := 0
	for len(p) > 0 {
		chunk := p[:min(len(p), maxFrame/2)]
		if err := t.send(w.kind, chunk); err != nil {
			return written, err
		}
		written += len(chunk)
		p = p[len(chunk):]
	}
	return written, nil
}

func (t *remoteTerm) Key() ssh.PublicKey { return t.key }
func (t *remoteTerm) ClientKey() string  { return t.hello.Client }
func (t *remoteTerm) Environ() []string  { return t.hello.Env }
func (t *remoteTerm) Window() line.Window {
	return line.Window{Width: t.hello.Width, Height: t.hello.Height}
}

func (t *remoteTerm) WindowChanges() <-chan line.Window { return t.changes }
func (t *remoteTerm) Resume() []byte                    { return t.hello.Resume }
func (t *remoteTerm) Context() context.Context          { return t.ctx }
func (t *remoteTerm) Close() error                      { return t.conn.Close() }
