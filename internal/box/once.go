package box

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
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
	return r.once(ctx, onceName(projectID), command, OnceTimeout, onceOutput, source)
}

// ErrBusy betyder att kontot redan provkör ett utkast i projektet.
var ErrBusy = errors.New("du provkör redan i det här projektet. Vänta tills det är klart")

// Draft är som Once men för en enskild medlem som provkör det som inte
// är sparat. Den krockar inte med projektets egen körning. Containern
// hör till kontot, så den stoppas om kontot stängs av. Avbryts ctx tas
// containern bort direkt.
func (r *Runner) Draft(ctx context.Context, projectID, accountID int64, command string, source func(io.Writer) error) (Result, error) {
	return r.draft(ctx, projectID, accountID, command, OnceTimeout, onceOutput, source)
}

func (r *Runner) draft(ctx context.Context, projectID, accountID int64, command string, limit time.Duration, output int, source func(io.Writer) error) (Result, error) {
	n := onceName(projectID) + "-a" + strconv.FormatInt(accountID, 10)
	names, err := r.names(ctx)
	if err != nil {
		return Result{}, ErrStart
	}
	if slices.Contains(names, n) {
		return Result{}, ErrBusy
	}
	return r.once(ctx, n, command, limit, output, source)
}

func (r *Runner) once(ctx context.Context, n, command string, limit time.Duration, output int, source func(io.Writer) error) (Result, error) {
	names, err := r.names(ctx)
	if err != nil {
		return Result{}, ErrStart
	}
	if len(names) >= r.cfg.Total {
		return Result{}, ErrFull
	}
	c := r.cfg
	memory := strconv.Itoa(c.MemoryMB) + "m"
	args := r.args("run", "--rm", "--interactive", "--pull", "never",
		"--name", n, "--label", "kodbox=1", "--hostname", "kodbox",
		"--network", "none",
		// Utskriften läses direkt. Den ska inte också fylla serverns logg.
		"--log-driver", "none",
		"--read-only",
		"--cap-drop", "all", "--security-opt", "no-new-privileges",
		"--memory", memory, "--memory-swap", memory,
		"--cpus", strconv.FormatFloat(c.CPUs, 'f', 2, 64),
		"--pids-limit", strconv.Itoa(c.PIDs),
		"--timeout", strconv.Itoa(int(limit.Seconds())),
		"--tmpfs", fmt.Sprintf("/work:rw,exec,nosuid,nodev,size=%dm", c.DiskMB),
		"--tmpfs", "/tmp:rw,exec,nosuid,nodev,size=64m",
		"--workdir", "/work", "--env", "HOME=/work",
		c.Image,
		// Koden kommer på standard in. Kommandot får sedan en tom
		// standard in, så att det inte kan vänta på något.
		"sh", "-c", `tar -xf - -C /work || exit 125; exec sh -c "$1" </dev/null`, "kodbox", command)

	// Podman avbryter själv efter limit. Gränsen här är till för
	// det fall då Podman inte svarar.
	ctx, cancel := context.WithTimeout(ctx, limit+20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Command, args...)
	reader, writer := io.Pipe()
	go func() { writer.CloseWithError(source(writer)) }()
	defer reader.Close()
	out := &tail{max: output}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = reader, out, out

	// Avbryts körningen ska den ta slut direkt, även om något som den
	// startade fortfarande håller i utskriften.
	cmd.WaitDelay = time.Second

	started := time.Now()
	err = cmd.Run()
	res := Result{Duration: time.Since(started), Output: out.String()}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case ctx.Err() != nil: // containern tas bort nedanför
		res.ExitCode = -1
	case errors.As(err, &exit):
		res.ExitCode = exit.ExitCode()
	default:
		return res, fmt.Errorf("%w: %v", ErrStart, err)
	}
	// Podman avbryter på sekunden, så tiden kan bli strax under gränsen.
	stopped := res.ExitCode != 0 && res.Duration >= limit-300*time.Millisecond
	if ctx.Err() != nil || stopped {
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
