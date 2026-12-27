package box

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
)

// ErrNoPython betyder att avbilden inte har Python.
var ErrNoPython = errors.New("containern har inget Python")

// pythonMark står före svaret, så att det går att skilja från annat som
// skrivs ut.
const pythonMark = "KODBOX-SVAR "

// pythonCheck tolkar filen utan att köra den. Inga enkla citattecken:
// texten står inom sådana i skalet.
const pythonCheck = `
import warnings
warnings.simplefilter("ignore")
try:
    compile(open("kod.py", "rb").read(), "kod.py", "exec", dont_inherit=True)
    print("KODBOX-SVAR ok")
except SyntaxError as e:
    print("KODBOX-SVAR", e.lineno or 1, e.offset or 1, " ".join(str(e.msg).split()))
except Exception as e:
    print("KODBOX-SVAR", 1, 1, " ".join(str(e).split()))
`

// PythonError är ett syntaxfel. Rad och kolumn räknas från ett.
type PythonError struct {
	Line, Col int
	Text      string
}

// CheckPython låter riktiga Python tolka texten i en engångscontainer,
// utan att köra den. Svaret är nil om det inte finns något syntaxfel.
func (r *Runner) CheckPython(ctx context.Context, projectID, accountID int64, text string) (*PythonError, error) {
	source := func(w io.Writer) error {
		out := tar.NewWriter(w)
		if err := out.WriteHeader(&tar.Header{Name: "kod.py", Mode: 0o644, Size: int64(len(text)), ModTime: time.Now()}); err != nil {
			return err
		}
		if _, err := io.WriteString(out, text); err != nil {
			return err
		}
		return out.Close()
	}
	res, err := r.Draft(ctx, projectID, accountID, "python3 -I -c '"+pythonCheck+"'", source)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(res.Output, "\n") {
		answer, ok := strings.CutPrefix(line, pythonMark)
		if !ok {
			continue
		}
		if answer == "ok" {
			return nil, nil
		}
		parts := strings.SplitN(answer, " ", 3)
		if len(parts) == 3 {
			row, _ := strconv.Atoi(parts[0])
			col, _ := strconv.Atoi(parts[1])
			return &PythonError{max(row, 1), max(col, 1), parts[2]}, nil
		}
	}
	if res.ExitCode == 127 {
		return nil, ErrNoPython
	}
	return nil, ErrStart
}
