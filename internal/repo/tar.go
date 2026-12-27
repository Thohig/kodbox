package repo

import (
	"archive/tar"
	"errors"
	"io"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// ErrTooBig betyder att koden inte ryms i det som tar emot den.
var ErrTooBig = errors.New("projektets kod är för stor")

// Tar skriver alla filer vid rev som ett tar-arkiv. Ett tomt arkiv ger
// ett tomt tar-arkiv. Länkar och undermoduler hoppas över, så att
// inget i arkivet kan peka utanför det.
func (s *Store) Tar(projectID int64, rev string, w io.Writer, limit int64) error {
	tw := tar.NewWriter(w)
	c, err := s.commit(projectID, rev)
	if errors.Is(err, ErrNotFound) {
		return tw.Close()
	}
	if err != nil {
		return err
	}
	tree, err := c.Tree()
	if err != nil {
		return err
	}
	var total int64
	err = tree.Files().ForEach(func(f *object.File) error {
		mode := int64(0o644)
		switch f.Mode {
		case filemode.Executable:
			mode = 0o755
		case filemode.Regular, filemode.Deprecated:
		default:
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
	return tw.Close()
}
