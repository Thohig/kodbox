package repo

import (
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/utils/diff"
)

const (
	textFileMax = 512 << 10 // större filer söks inte igenom
	textsMax    = 8 << 20   // text som läses in per projekt
	textsKept   = 4         // commits som finns kvar i minnet
)

// Source är en textfil i ett arkiv.
type Source struct{ Path, Text string }

// textCache har kvar de senast lästa projekten i minnet, så att inte
// varje sökning läser om hela arkivet.
type textCache struct {
	mu   sync.Mutex
	list []texts // senast använd sist
}

type texts struct {
	project int64
	commit  string
	files   []Source
	partial bool
}

func (c *textCache) get(project int64, commit string) (texts, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, t := range c.list {
		if t.project == project && t.commit == commit {
			c.list = append(append(c.list[:i:i], c.list[i+1:]...), t)
			return t, true
		}
	}
	return texts{}, false
}

func (c *textCache) put(t texts) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.list = append(c.list, t); len(c.list) > textsKept {
		c.list = append([]texts(nil), c.list[len(c.list)-textsKept:]...)
	}
}

func (c *textCache) drop(project int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var kept []texts
	for _, t := range c.list {
		if t.project != project {
			kept = append(kept, t)
		}
	}
	c.list = kept
}

// Texts ger alla textfiler vid rev, för att söka i. Binära och mycket
// stora filer hoppas över. partial är sant om projektet är så stort att
// allt inte kom med. Svaret delas av flera och får inte ändras.
func (s *Store) Texts(projectID int64, rev string) (files []Source, partial bool, err error) {
	c, err := s.commit(projectID, rev)
	if err != nil {
		return nil, false, err
	}
	hash := c.Hash.String()
	if t, ok := s.texts.get(projectID, hash); ok {
		return t.files, t.partial, nil
	}
	tree, err := c.Tree()
	if err != nil {
		return nil, false, err
	}
	total := 0
	err = tree.Files().ForEach(func(f *object.File) error {
		if !f.Mode.IsRegular() && f.Mode.String() != "0100755" || f.Size > textFileMax {
			return nil
		}
		if binary, err := f.IsBinary(); err != nil || binary {
			return err
		}
		if total += int(f.Size); total > textsMax {
			partial = true
			return storer.ErrStop
		}
		r, err := f.Reader()
		if err != nil {
			return err
		}
		defer r.Close()
		data, err := io.ReadAll(io.LimitReader(r, textFileMax))
		files = append(files, Source{f.Name, string(data)})
		return err
	})
	if err != nil && !errors.Is(err, storer.ErrStop) {
		return nil, false, err
	}
	s.texts.put(texts{projectID, hash, files, partial})
	return files, partial, nil
}

// diffContext är hur många oförändrade rader som visas runt en ändring.
const diffContext = 3

// Diff ger ändringarna mellan två texter som en vanlig diff, utan
// filhuvud. Är texterna lika är svaret tomt.
func Diff(old, fresh string) string {
	type row struct {
		mark byte
		text string
	}
	var rows []row
	for _, d := range diff.DoWithTimeout(old, fresh, 2*time.Second) {
		mark := byte(' ')
		if d.Type < 0 {
			mark = '-'
		} else if d.Type > 0 {
			mark = '+'
		}
		for _, line := range strings.SplitAfter(d.Text, "\n") {
			if line != "" {
				rows = append(rows, row{mark, strings.TrimSuffix(line, "\n")})
			}
		}
	}
	show := make([]bool, len(rows))
	for i, r := range rows {
		if r.mark != ' ' {
			for j := max(i-diffContext, 0); j <= min(i+diffContext, len(rows)-1); j++ {
				show[j] = true
			}
		}
	}
	var b strings.Builder
	oldLine, newLine := 1, 1
	for i := 0; i < len(rows); i++ {
		if show[i] && (i == 0 || !show[i-1]) {
			olds, news := 0, 0
			for j := i; j < len(rows) && show[j]; j++ {
				if rows[j].mark != '+' {
					olds++
				}
				if rows[j].mark != '-' {
					news++
				}
			}
			b.WriteString("@@ -" + strconv.Itoa(oldLine) + "," + strconv.Itoa(olds) + " +" + strconv.Itoa(newLine) + "," + strconv.Itoa(news) + " @@\n")
		}
		if show[i] {
			b.WriteByte(rows[i].mark)
			b.WriteString(rows[i].text + "\n")
		}
		if rows[i].mark != '+' {
			oldLine++
		}
		if rows[i].mark != '-' {
			newLine++
		}
	}
	return b.String()
}
