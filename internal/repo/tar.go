package repo

import (
	"archive/tar"
	"errors"
	"io"
	"maps"
	"slices"
	"time"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// ErrTooBig betyder att koden inte ryms i det som tar emot den.
var ErrTooBig = errors.New("projektets kod är för stor")

// Tar skriver alla filer vid rev som ett tar-arkiv. Ett tomt arkiv ger
// ett tomt tar-arkiv. Länkar och undermoduler hoppas över, så att
// inget i arkivet kan peka utanför det.
func (s *Store) Tar(projectID int64, rev string, w io.Writer, limit int64) error {
	return s.TarWith(projectID, rev, nil, w, limit)
}

// TarWith är som Tar, men filerna i unsaved (sökväg till innehåll)
// ersätter eller läggs till dem i arkivet.
func (s *Store) TarWith(projectID int64, rev string, unsaved map[string]string, w io.Writer, limit int64) error {
	tw := tar.NewWriter(w)
	var total int64
	modes := map[string]int64{}
	drafts := func() error {
		for _, name := range slices.Sorted(maps.Keys(unsaved)) {
			text := unsaved[name]
			if total += int64(len(text)); total > limit {
				return ErrTooBig
			}
			mode := int64(0o644)
			if modes[name] != 0 {
				mode = modes[name]
			}
			if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(text)), ModTime: time.Now()}); err != nil {
				return err
			}
			if _, err := io.WriteString(tw, text); err != nil {
				return err
			}
		}
		return tw.Close()
	}
	c, err := s.commit(projectID, rev)
	if errors.Is(err, ErrNotFound) {
		return drafts()
	}
	if err != nil {
		return err
	}
	tree, err := c.Tree()
	if err != nil {
		return err
	}
	err = tree.Files().ForEach(func(f *object.File) error {
		mode := int64(0o644)
		switch f.Mode {
		case filemode.Executable:
			mode = 0o755
		case filemode.Regular, filemode.Deprecated:
		default:
			return nil
		}
		if _, ok := unsaved[f.Name]; ok {
			modes[f.Name] = mode
			return nil
		}
		if total += f.Size; total > limit {
			return ErrTooBig
		}
		if err := tw.WriteHeader(&tar.Header{Name: f.Name, Mode: mode, Size: f.Size, ModTime: c.Committer.When}); err != nil {
			return err
		}
		r, err := f.Reader()
		if err != nil {
			return err
		}
		defer r.Close()
		_, err = io.Copy(tw, r)
		return err
	})
	if err != nil {
		return err
	}
	return drafts()
}
