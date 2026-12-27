package box

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// OnceTimeout är hur länge en engångskörning får hålla på.
const OnceTimeout = time.Minute

// onceOutput är hur mycket av utskriften som behålls: slutet av den.
const onceOutput = 64 * 1024

// Result är hur en engångskörning gick.
type Result struct {
	ExitCode int
	TimedOut bool
	Duration time.Duration
	Output   string // slutet av det kommandot skrev, både utskrift och fel
}

func onceName(projectID int64) string { return fmt.Sprintf("kodbox-once-p%d", projectID) }

// Once kör ett kommando i en ny container med projektets kod i /work,
// väntar tills det är klart och tar bort containern. Isoleringen och
// gränserna är samma som för en vanlig container, men tiden är kort.
// source skriver projektets kod som ett tar-arkiv.
//
// Namnet gör att ett projekt bara kan ha en körning i taget, och
// körningen räknas mot serverns tak för containrar.
func (r *Runner) Once(ctx context.Context, projectID int64, command string, source func(io.Writer) error) (Result, error) {
	names, err := r.names(ctx)
	if err != nil {
		return Result{}, ErrStart
	}
	if len(names) >= r.cfg.Total {
		return Result{}, ErrFull
	}
	c, n := r.cfg, onceName(projectID)
	memory := strconv.Itoa(c.MemoryMB) + "m"
	args := r.args("run", "--rm", "--interactive", "--pull", "never",
		"--name", n, "--label", "kodbox=1", "--hostname", "kodbox",
		"--network", "none",
		"--read-only",
		"--cap-drop", "all", "--security-opt", "no-new-privileges",
		"--memory", memory, "--memory-swap", memory,
		"--cpus", strconv.FormatFloat(c.CPUs, 'f', 2, 64),
		"--pids-limit", strconv.Itoa(c.PIDs),
		"--timeout", strconv.Itoa(int(OnceTimeout.Seconds())),
		"--tmpfs", fmt.Sprintf("/work:rw,exec,nosuid,nodev,size=%dm", c.DiskMB),
		"--tmpfs", "/tmp:rw,exec,nosuid,nodev,size=64m",
		"--workdir", "/work", "--env", "HOME=/work",
		c.Image,
		// Koden kommer på standard in. Kommandot får sedan en tom
		// standard in, så att det inte kan vänta på något.
		"sh", "-c", `tar -xf - -C /work || exit 125; exec sh -c "$1" </dev/null`, "kodbox", command)

	// Podman avbryter själv efter OnceTimeout. Gränsen här är till för
	// det fall då Podman inte svarar.
	ctx, cancel := context.WithTimeout(ctx, OnceTimeout+20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Command, args...)
	reader, writer := io.Pipe()
	go func() { writer.CloseWithError(source(writer)) }()
	defer reader.Close()
	out := &tail{max: onceOutput}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = reader, out, out

	started := time.Now()
	err = cmd.Run()
	res := Result{Duration: time.Since(started), Output: out.String()}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		res.ExitCode = exit.ExitCode()
	default:
		return res, fmt.Errorf("%w: %v", ErrStart, err)
	}
	if ctx.Err() != nil || res.Duration >= OnceTimeout {
		res.TimedOut = true
		r.podman(context.Background(), nil, "rm", "--force", "--time", "1", n)
	}
	if res.ExitCode == 125 && !res.TimedOut {
		// Podmans eget fel, eller så gick koden inte att packa upp.
		return res, fmt.Errorf("%w: %s", ErrStart, res.Output)
	}
	return res, nil
}

// tail behåller slutet av det som skrivs till den.
type tail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*t.max {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf[max(len(t.buf)-t.max, 0):])
}
