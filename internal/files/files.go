// Package files lagrar innehållet i filarkivets filer på disk. Vad som
// får laddas upp, av vem och hur mycket bestäms av paketet core; här
// finns bara byten.
//
// Varje fil ligger under ett slumpat namn (blob). En uppladdning skrivs
// först till en tillfällig fil och får sitt riktiga namn när den är
// klar, så att en avbruten uppladdning aldrig syns som en fil.
package files

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const tempPrefix = "tmp-"

// ErrTooBig betyder att uppladdningen gick över sin gräns.
var ErrTooBig = errors.New("filen är större än vad som får plats")

type Store struct{ dir string }

// New öppnar lagringen i mappen dir.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Sweep städar bort uppladdningar som blev avbrutna när programmet
// senast stängdes. Bara servern ska göra det, när den startar: ett
// kommando som körs bredvid skulle ta bort det som är på väg in.
func (s *Store) Sweep() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix) {
			os.Remove(filepath.Join(s.dir, e.Name()))
		}
	}
	return nil
}

// path ger filens plats på disk. Bara namn som Create har gett godkänns.
func (s *Store) path(blob string) (string, error) {
	if len(blob) != 32 {
		return "", os.ErrNotExist
	}
	if _, err := hex.DecodeString(blob); err != nil {
		return "", os.ErrNotExist
	}
	return filepath.Join(s.dir, blob), nil
}

// Open öppnar en fils innehåll för läsning.
func (s *Store) Open(blob string) (*os.File, error) {
	path, err := s.path(blob)
	if err != nil {
		return nil, err
	}
	return os.Open(path)
}

// Delete tar bort en fils innehåll. Att det redan är borta är inget fel.
func (s *Store) Delete(blob string) error {
	path, err := s.path(blob)
	if err != nil {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Upload är en uppladdning som pågår. Den tar emot bitar i vilken
// ordning som helst, som sftp skickar dem.
type Upload struct {
	store *Store
	blob  string
	limit int64

	mu   sync.Mutex
	file *os.File
	over bool
}

// Create börjar en uppladdning som får bli högst limit byte.
func (s *Store) Create(limit int64) (*Upload, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	blob := hex.EncodeToString(raw[:])
	file, err := os.OpenFile(filepath.Join(s.dir, tempPrefix+blob), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	return &Upload{store: s, blob: blob, limit: limit, file: file}, nil
}

func (u *Upload) WriteAt(p []byte, off int64) (int, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.file == nil {
		return 0, os.ErrClosed
	}
	if off < 0 || off+int64(len(p)) > u.limit {
		u.over = true
		return 0, ErrTooBig
	}
	return u.file.WriteAt(p, off)
}

// Abort kastar uppladdningen.
func (u *Upload) Abort() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.file != nil {
		name := u.file.Name()
		u.file.Close()
		u.file = nil
		os.Remove(name)
	}
}

// Commit avslutar uppladdningen och ger filens namn på disk, storlek
// och SHA-256-summa. Efter ett fel är uppladdningen kastad.
func (u *Upload) Commit() (blob string, size int64, sum string, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.file == nil {
		return "", 0, "", os.ErrClosed
	}
	file := u.file
	u.file = nil
	defer func() {
		file.Close()
		if err != nil {
			os.Remove(file.Name())
		}
	}()
	if u.over {
		return "", 0, "", ErrTooBig
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return "", 0, "", err
	}
	hash := sha256.New()
	if size, err = io.Copy(hash, file); err != nil {
		return "", 0, "", err
	}
	if err = file.Sync(); err != nil {
		return "", 0, "", err
	}
	if err = os.Rename(file.Name(), filepath.Join(u.store.dir, u.blob)); err != nil {
		return "", 0, "", err
	}
	return u.blob, size, hex.EncodeToString(hash.Sum(nil)), nil
}
