// Package box kör ett projekts kod i en isolerad container och ger
// användaren en terminal i den. Containern startas med Podman, utan
// root, och lever utanför Kodbox: den finns kvar när Kodbox uppdateras
// och när användaren lägger på, tills dess tid är slut eller den
// stoppas.
//
// Varje medlem får sin egen container per projekt, med en kopia av
// projektets kod. Inget i containern förs tillbaka till projektet.
//
// Isoleringen är Linuxkärnans. Den räcker för medlemmar man känner,
// inte för kod från vem som helst.
package box

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"

	"kodbox/internal/door"
)

// Config är gränserna för en container.
type Config struct {
	Command    string // podman
	Socket     string // Podmans socket hos en annan användare, tom = kör Podman direkt
	Image      string // avbilden, som måste finnas hämtad på servern
	MemoryMB   int    // minne, där även filerna i /work räknas
	DiskMB     int    // storleken på /work
	CPUs       float64
	PIDs       int
	Lifetime   time.Duration // sedan stoppas containern av sig själv
	PerAccount int           // samtidiga containrar per konto
	Total      int           // samtidiga containrar på servern
}

var (
	ErrTooMany = errors.New("du har redan så många containrar igång som du får ha. Stoppa en först")
	ErrFull    = errors.New("det körs redan så många containrar som servern klarar. Försök senare")
	ErrStart   = errors.New("containern gick inte att starta")
)

type Runner struct {
	cfg Config

	mu      sync.Mutex
	evaling map[int64]bool // konton som kör Python från chatten just nu
}

func New(cfg Config) *Runner { return &Runner{cfg: cfg} }

// Lifetime är hur länge en container lever.
func (r *Runner) Lifetime() time.Duration { return r.cfg.Lifetime }

func name(projectID, accountID int64) string {
	return fmt.Sprintf("kodbox-p%d-a%d", projectID, accountID)
}

// args lägger till vägen till Podman-tjänsten. Med en socket körs
// containrarna av en annan användare än Kodbox, så att den som tar sig
// ut ur en container inte kommer åt Kodbox databas och nycklar.
func (r *Runner) args(args ...string) []string {
	if r.cfg.Socket == "" {
		return args
	}
	return append([]string{"--remote", "--url", "unix://" + r.cfg.Socket}, args...)
}

func (r *Runner) podman(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.cfg.Command, r.args(args...)...)
	var out, errOut bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}

// Running säger om kontots container för projektet finns.
func (r *Runner) Running(ctx context.Context, projectID, accountID int64) bool {
	_, err := r.podman(ctx, nil, "container", "exists", name(projectID, accountID))
	return err == nil
}

// Stop tar bort kontots container för projektet, med allt i den.
func (r *Runner) Stop(ctx context.Context, projectID, accountID int64) error {
	_, err := r.podman(ctx, nil, "rm", "--force", "--time", "2", name(projectID, accountID))
	return err
}

// StopAccount tar bort alla containrar som hör till ett konto.
func (r *Runner) StopAccount(ctx context.Context, accountID int64) {
	names, _ := r.names(ctx)
	for _, n := range names {
		if strings.HasSuffix(n, "-a"+strconv.FormatInt(accountID, 10)) {
			r.podman(ctx, nil, "rm", "--force", "--time", "2", n)
		}
	}
}

func (r *Runner) names(ctx context.Context) ([]string, error) {
	out, err := r.podman(ctx, nil, "ps", "--all", "--filter", "label=kodbox=1", "--format", "{{.Names}}")
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

// start skapar containern och lägger projektets kod i /work.
func (r *Runner) start(ctx context.Context, n string, accountID int64, source func(io.Writer) error) error {
	names, err := r.names(ctx)
	if err != nil {
		return ErrStart
	}
	mine := 0
	for _, other := range names {
		if strings.HasSuffix(other, "-a"+strconv.FormatInt(accountID, 10)) {
			mine++
		}
	}
	switch {
	case mine >= r.cfg.PerAccount:
		return ErrTooMany
	case len(names) >= r.cfg.Total:
		return ErrFull
	}
	c := r.cfg
	memory := strconv.Itoa(c.MemoryMB) + "m"
	_, err = r.podman(ctx, nil, "run", "--detach", "--rm", "--pull", "never",
		"--name", n, "--label", "kodbox=1", "--hostname", "kodbox",
		"--network", "none", // inget nät, varken ut eller in
		"--read-only", // systemet går inte att ändra
		"--cap-drop", "all", "--security-opt", "no-new-privileges",
		"--memory", memory, "--memory-swap", memory,
		"--cpus", strconv.FormatFloat(c.CPUs, 'f', 2, 64),
		"--pids-limit", strconv.Itoa(c.PIDs),
		"--timeout", strconv.Itoa(int(c.Lifetime.Seconds())),
		"--tmpfs", fmt.Sprintf("/work:rw,exec,nosuid,nodev,size=%dm", c.DiskMB),
		"--tmpfs", "/tmp:rw,exec,nosuid,nodev,size=64m",
		"--workdir", "/work", "--env", "HOME=/work",
		c.Image, "sleep", "infinity")
	if err != nil {
		return fmt.Errorf("%w: %v", ErrStart, err)
	}
	if source == nil {
		return nil
	}
	reader, writer := io.Pipe()
	go func() { writer.CloseWithError(source(writer)) }()
	if _, err := r.podman(ctx, reader, "exec", "--interactive", n, "tar", "-xf", "-", "-C", "/work"); err != nil {
		reader.CloseWithError(err)
		r.podman(context.WithoutCancel(ctx), nil, "rm", "--force", n)
		return fmt.Errorf("%w: koden gick inte att kopiera in: %v", ErrStart, err)
	}
	return nil
}

var termPattern = regexp.MustCompile(`^[a-zA-Z0-9._+-]{1,32}$`)

// Program ger en door som öppnar kontots container för projektet.
// source skriver projektets kod som ett tar-arkiv, och anropas bara när
// containern skapas.
func (r *Runner) Program(projectID int64, source func(io.Writer) error) door.Program {
	return program{r, projectID, source}
}

type program struct {
	r         *Runner
	projectID int64
	source    func(io.Writer) error
}

func (p program) Run(ctx context.Context, who door.Caller, t door.Terminal) error {
	r, n := p.r, name(p.projectID, who.AccountID)
	if r.Running(ctx, p.projectID, who.AccountID) {
		io.WriteString(t.Out, "Ansluter till din container ...\r\n")
	} else {
		io.WriteString(t.Out, "Startar en container med projektets kod ...\r\n")
		if err := r.start(ctx, n, who.AccountID, p.source); err != nil {
			return err
		}
	}
	fmt.Fprintf(t.Out, "Du är i /work. Inget nät. Skriv exit för att gå tillbaka till Kodbox.\r\n\r\n")

	term := t.Term
	if !termPattern.MatchString(term) {
		term = "xterm"
	}
	cmd := exec.CommandContext(ctx, r.cfg.Command, r.args("exec", "--interactive", "--tty", "--env", "TERM="+term, "--workdir", "/work", n,
		"sh", "-c", "command -v bash >/dev/null 2>&1 && exec bash; exec sh")...)
	size := func(w door.Window) *pty.Winsize {
		return &pty.Winsize{Cols: uint16(max(w.Width, 20)), Rows: uint16(max(w.Height, 5))}
	}
	tty, err := pty.StartWithSize(cmd, size(t.Size))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrStart, err)
	}
	defer tty.Close()
	go io.Copy(tty, t.In) // slutar när dörren stängs
	done := make(chan struct{})
	go func() {
		io.Copy(t.Out, tty)
		close(done)
	}()
	for {
		select {
		case w := <-t.Resize:
			pty.Setsize(tty, size(w))
		case <-done:
			cmd.Wait()
			return ctx.Err()
		case <-ctx.Done():
			cmd.Process.Signal(os.Interrupt)
			cmd.Wait()
			return ctx.Err()
		}
	}
}

// ErrNotRunning betyder att kontot inte har någon container för
// projektet.
var ErrNotRunning = errors.New("du har ingen container igång för projektet. Starta den först")

// Put lägger en fil i /work i kontots container för projektet. file
// ska vara ett rent filnamn, utan mappar.
func (r *Runner) Put(ctx context.Context, projectID, accountID int64, file string, size int64, content io.Reader) error {
	if !r.Running(ctx, projectID, accountID) {
		return ErrNotRunning
	}
	reader, writer := io.Pipe()
	go func() {
		out := tar.NewWriter(writer)
		err := out.WriteHeader(&tar.Header{Name: file, Mode: 0o644, Size: size, ModTime: time.Now()})
		if err == nil {
			_, err = io.CopyN(out, content, size)
		}
		if err == nil {
			err = out.Close()
		}
		writer.CloseWithError(err)
	}()
	_, err := r.podman(ctx, reader, "exec", "--interactive", name(projectID, accountID), "tar", "-xf", "-", "-C", "/work")
	reader.CloseWithError(err)
	return err
}
