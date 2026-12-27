package box

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"strings"
	"time"
)

// EvalTimeout är hur länge en rad Python från chatten får hålla på.
const EvalTimeout = 10 * time.Second

// ErrEvalBusy betyder att kontot redan kör Python från chatten.
var ErrEvalBusy = errors.New("din förra rad Python kör fortfarande. Vänta tills den är klar")

// pythonEval kör filen som den vore skriven vid Pythons prompt: är det
// sista ett uttryck skrivs dess värde ut. Av ett fel visas bara sista
// raden. Inga enkla citattecken: texten står inom sådana i skalet.
const pythonEval = `
import ast, sys, traceback
try:
    tree = ast.parse(open("kod.py", encoding="utf-8").read(), "chatten")
    last = None
    if tree.body and isinstance(tree.body[-1], ast.Expr):
        last = ast.Expression(tree.body.pop().value)
    names = {"__name__": "__main__"}
    exec(compile(tree, "chatten", "exec"), names)
    if last is not None:
        value = eval(compile(last, "chatten", "eval"), names)
        if value is not None:
            print(repr(value))
except Exception as e:
    sys.stdout.flush()
    print("".join(traceback.format_exception_only(type(e), e)).strip().splitlines()[-1])
    sys.exit(1)
`

// Eval kör en kort bit Python i en tom engångscontainer, utan kod från
// något projekt. Varje konto kan köra en i taget.
func (r *Runner) Eval(ctx context.Context, accountID int64, code string) (Result, error) {
	return r.python(ctx, accountID, pythonEval, code, onceOutput)
}

// python kör script, som i sin tur kör code ur filen kod.py. Av
// utskriften behålls slutet, högst output byte.
func (r *Runner) python(ctx context.Context, accountID int64, script, code string, output int) (Result, error) {
	// Att fråga Podman räcker inte: två rader tätt efter varandra hinner
	// båda fråga innan den första containern finns.
	r.mu.Lock()
	if r.evaling[accountID] {
		r.mu.Unlock()
		return Result{}, ErrEvalBusy
	}
	if r.evaling == nil {
		r.evaling = map[int64]bool{}
	}
	r.evaling[accountID] = true
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.evaling, accountID)
		r.mu.Unlock()
	}()
	source := func(w io.Writer) error {
		out := tar.NewWriter(w)
		// Tiden ligger bakåt: tar avrundar den, och varnar i svaret om filen
		// kommer från framtiden.
		if err := out.WriteHeader(&tar.Header{Name: "kod.py", Mode: 0o644, Size: int64(len(code)), ModTime: time.Now().Add(-time.Minute)}); err != nil {
			return err
		}
		if _, err := io.WriteString(out, code); err != nil {
			return err
		}
		return out.Close()
	}
	// Projekt noll finns inte, så namnet krockar inte med en provkörning.
	res, err := r.draft(ctx, 0, accountID, "python3 -I -c '"+script+"'", EvalTimeout, output, source)
	if errors.Is(err, ErrBusy) {
		return res, ErrEvalBusy
	}
	if err == nil && res.ExitCode == 127 {
		return res, ErrNoPython
	}
	res.Output = strings.TrimRight(res.Output, "\n")
	if err == nil && res.ExitCode == 137 && !res.TimedOut {
		// Linux stoppade koden. Skalet skriver då bara "Killed".
		res.Output = strings.TrimSpace(strings.TrimSuffix(res.Output, "Killed") + "\nAvbruten: koden tog för mycket minne")
	}
	return res, err
}
