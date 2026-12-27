package box

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// filmOutput rymmer det mesta en film kan bli: 60 bilder på 12 rader.
const filmOutput = 1024 * 1024

const filmMark = "KODBOX-FILM "

// pythonFilm kör filen och samlar bilderna: bild() tar det som har
// skrivits ut sedan förra bilden, och bild(text) tar texten. Är det sista
// ett uttryck som ger flera värden blir varje värde en bild. Koden stoppas
// vid sextio bilder, så "while True" fungerar. Inga enkla citattecken:
// texten står inom sådana i skalet. Skriver koden något eget på samma
// form gör det ingen skada: core rensar och begränsar allt.
const pythonFilm = `
import ast, io, json, sys, traceback
real, frames, error = sys.stdout, [], ""
sys.stdout = io.StringIO()
class Full(BaseException):
    pass
def add(text):
    frames.append("\n".join(row[:100] for row in text.split("\n")[:12]))
    if len(frames) >= 60:
        raise Full
def bild(*what):
    text = " ".join(str(w) for w in what) if what else sys.stdout.getvalue()
    sys.stdout.seek(0)
    sys.stdout.truncate(0)
    add(text)
try:
    tree = ast.parse(open("kod.py", encoding="utf-8").read(), "chatten")
    last = None
    if tree.body and isinstance(tree.body[-1], ast.Expr):
        last = ast.Expression(tree.body.pop().value)
    names = {"__name__": "__main__", "bild": bild}
    exec(compile(tree, "chatten", "exec"), names)
    if last is not None:
        value = eval(compile(last, "chatten", "eval"), names)
        if isinstance(value, str) or value is not None and not hasattr(value, "__iter__"):
            bild(value)
        elif value is not None:
            for one in value:
                bild(one)
    if sys.stdout.getvalue().strip():
        bild()
except (Full, SystemExit):
    pass
except Exception as e:
    error = "".join(traceback.format_exception_only(type(e), e)).strip().splitlines()[-1]
sys.stdout = real
print("\nKODBOX-FILM " + json.dumps({"frames": frames, "error": error}))
`

// Film kör en kort bit Python som Eval, men ger bilderna den ritar. note
// säger vad som gick fel i koden, om något gjorde det.
func (r *Runner) Film(ctx context.Context, accountID int64, code string) (frames []string, note string, err error) {
	res, err := r.python(ctx, accountID, pythonFilm, code, filmOutput)
	if err != nil {
		return nil, "", err
	}
	if res.TimedOut {
		return nil, fmt.Sprintf("Avbruten efter %d sekunder, utan bilder", int(EvalTimeout.Seconds())), nil
	}
	lines := strings.Split(res.Output, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		answer, ok := strings.CutPrefix(lines[i], filmMark)
		if !ok {
			continue
		}
		var film struct {
			Frames []string `json:"frames"`
			Error  string   `json:"error"`
		}
		if json.Unmarshal([]byte(answer), &film) != nil {
			break
		}
		return film.Frames, film.Error, nil
	}
	if res.ExitCode != 0 && res.Output != "" {
		return nil, res.Output, nil
	}
	return nil, "", errors.New("filmen gick inte att läsa")
}
