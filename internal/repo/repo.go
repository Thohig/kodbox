// Package repo lagrar projektens Git-arkiv på disk och läser ur dem:
// filträd, filer, historik och ändringar.
//
// Paketet kontrollerar ingen behörighet. Det gör core, som bestämmer
// vilket projekt-id någon får komma åt. Ett arkivs plats på disk byggs
// bara av det id:t, aldrig av något en användare har skrivit.
package repo

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
)

const (
	DefaultBranch = "main"

	// MaxFileSize är den största fil som läses in för att visas.
	MaxFileSize = 1 << 20
	// maxDiffSize är hur mycket av en ändring som visas.
	maxDiffSize = 256 << 10
	// maxWalk är hur många commits som gås igenom när nya commits räknas.
	maxWalk = 5000
)

var (
	ErrNotFound = errors.New("finns inte")
	ErrTooLarge = errors.New("filen är för stor för att visas")
)

type Store struct {
	dir   string
	texts textCache

	mu       sync.Mutex
	fetching map[int64]chan struct{} // en hämtning i taget per projekt
}

// New ger lagringen i mappen dir, som skapas vid behov.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir, fetching: map[int64]chan struct{}{}}, nil
}

// Path är arkivets plats på disk.
func (s *Store) Path(projectID int64) string {
	return filepath.Join(s.dir, fmt.Sprintf("%d.git", projectID))
}

// Create skapar ett tomt arkiv för projektet.
func (s *Store) Create(projectID int64) error {
	r, err := git.PlainInitWithOptions(s.Path(projectID), &git.PlainInitOptions{
		Bare:        true,
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName(DefaultBranch)},
	})
	if err != nil {
		return err
	}
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	// Historia som andra har hämtat får inte skrivas över, och inga
	// program i arkivet körs när någon skickar kod.
	cfg.Raw.Section("receive").SetOption("denyNonFastForwards", "true")
	cfg.Raw.Section("core").SetOption("hooksPath", os.DevNull)
	return r.SetConfig(cfg)
}

// Delete tar bort arkivet. Att det redan är borta är inget fel.
func (s *Store) Delete(projectID int64) error {
	s.texts.drop(projectID)
	return os.RemoveAll(s.Path(projectID))
}

// Size är arkivets storlek på disk i byte.
func (s *Store) Size(projectID int64) (int64, error) {
	var total int64
	err := filepath.WalkDir(s.Path(projectID), func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err == nil {
			total += info.Size()
		}
		return nil
	})
	return total, err
}

func (s *Store) open(projectID int64) (*git.Repository, error) {
	r, err := git.PlainOpen(s.Path(projectID))
	if errors.Is(err, git.ErrRepositoryNotExists) {
		return nil, ErrNotFound
	}
	return r, err
}

// Branches listar grenarna, huvudgrenen först. Ett tomt arkiv har inga.
func (s *Store) Branches(projectID int64) ([]string, error) {
	refs, err := s.Refs(projectID)
	if err != nil {
		return nil, err
	}
	var names []string
	for name := range refs {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == DefaultBranch) != (names[j] == DefaultBranch) {
			return names[i] == DefaultBranch
		}
		return names[i] < names[j]
	})
	return names, nil
}

// Refs ger varje gren och commiten den pekar på.
func (s *Store) Refs(projectID int64) (map[string]string, error) {
	r, err := s.open(projectID)
	if err != nil {
		return nil, err
	}
	iter, err := r.Branches()
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		refs[ref.Name().Short()] = ref.Hash().String()
		return nil
	})
	return refs, err
}

// commit slår upp en gren eller en commit.
func (s *Store) commit(projectID int64, rev string) (*object.Commit, error) {
	r, err := s.open(projectID)
	if err != nil {
		return nil, err
	}
	var hash plumbing.Hash
	if ref, err := r.Reference(plumbing.NewBranchReferenceName(rev), true); err == nil {
		hash = ref.Hash()
	} else if plumbing.IsHash(rev) {
		hash = plumbing.NewHash(rev)
	} else {
		return nil, ErrNotFound
	}
	c, err := r.CommitObject(hash)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return nil, ErrNotFound
	}
	return c, err
}

// cleanPath gör om en sökväg i arkivet till ren form. "" är roten.
func cleanPath(p string) (string, error) {
	p = path.Clean("/" + p)[1:]
	if strings.Contains(p, "\x00") {
		return "", ErrNotFound
	}
	return p, nil
}

type Entry struct {
	Name string
	Dir  bool
	Size int64 // för filer
}

// Tree listar en mapp i arkivet vid rev: mappar först, sedan filer.
func (s *Store) Tree(projectID int64, rev, dir string) ([]Entry, error) {
	dir, err := cleanPath(dir)
	if err != nil {
		return nil, err
	}
	c, err := s.commit(projectID, rev)
	if err != nil {
		return nil, err
	}
	tree, err := c.Tree()
	if err == nil && dir != "" {
		tree, err = tree.Tree(dir)
	}
	if errors.Is(err, object.ErrDirectoryNotFound) || errors.Is(err, object.ErrEntryNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(tree.Entries))
	for _, e := range tree.Entries {
		entry := Entry{Name: e.Name, Dir: e.Mode == filemode.Dir}
		if e.Mode.IsFile() {
			entry.Size, _ = tree.Size(e.Name)
		}
		entries = append(entries, entry)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

type File struct {
	Text   string
	Binary bool // då är Text tom
	Size   int64
	Hash   string // innehållets hash i arkivet
}

// File läser en fil ur arkivet vid rev.
func (s *Store) File(projectID int64, rev, name string) (File, error) {
	name, err := cleanPath(name)
	if err != nil || name == "" {
		return File{}, ErrNotFound
	}
	c, err := s.commit(projectID, rev)
	if err != nil {
		return File{}, err
	}
	f, err := c.File(name)
	if errors.Is(err, object.ErrFileNotFound) {
		return File{}, ErrNotFound
	}
	if err != nil {
		return File{}, err
	}
	file := File{Size: f.Size, Hash: f.Hash.String()}
	if f.Size > MaxFileSize {
		return file, ErrTooLarge
	}
	if file.Binary, err = f.IsBinary(); err != nil || file.Binary {
		return file, err
	}
	reader, err := f.Reader()
	if err != nil {
		return file, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, MaxFileSize))
	file.Text = string(data)
	return file, err
}

type Commit struct {
	Hash    string
	Author  string
	Email   string
	When    time.Time
	Subject string // första raden
	Message string // allt
}

// Short är de första tecknen i hashen, som i git log --oneline.
func (c Commit) Short() string { return c.Hash[:min(len(c.Hash), 7)] }

func toCommit(c *object.Commit) Commit {
	subject, _, _ := strings.Cut(strings.TrimSpace(c.Message), "\n")
	return Commit{Hash: c.Hash.String(), Author: c.Author.Name, Email: c.Author.Email,
		When: c.Author.When, Subject: subject, Message: strings.TrimSpace(c.Message)}
}

// Log ger historiken från rev, nyast först. skip hoppar över de första.
func (s *Store) Log(projectID int64, rev string, skip, limit int) ([]Commit, error) {
	start, err := s.commit(projectID, rev)
	if err != nil {
		return nil, err
	}
	r, err := s.open(projectID)
	if err != nil {
		return nil, err
	}
	iter, err := r.Log(&git.LogOptions{From: start.Hash, Order: git.LogOrderCommitterTime})
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	var list []Commit
	err = iter.ForEach(func(c *object.Commit) error {
		if skip > 0 {
			skip--
			return nil
		}
		list = append(list, toCommit(c))
		if len(list) >= limit {
			return storer.ErrStop
		}
		return nil
	})
	return list, err
}

// Show ger en commit och dess ändringar som en vanlig diff. En mycket
// stor diff kortas, och truncated är då sant.
func (s *Store) Show(projectID int64, hash string) (c Commit, diff string, truncated bool, err error) {
	if !plumbing.IsHash(hash) {
		return c, "", false, ErrNotFound
	}
	commit, err := s.commit(projectID, hash)
	if err != nil {
		return c, "", false, err
	}
	tree, err := commit.Tree()
	if err != nil {
		return c, "", false, err
	}
	before := &object.Tree{} // den första commiten jämförs med ingenting
	if commit.NumParents() > 0 {
		parent, err := commit.Parent(0)
		if err != nil {
			return c, "", false, err
		}
		if before, err = parent.Tree(); err != nil {
			return c, "", false, err
		}
	}
	patch, err := before.Patch(tree)
	if err != nil {
		return c, "", false, err
	}
	diff = patch.String()
	if len(diff) > maxDiffSize {
		diff, truncated = strings.ToValidUTF8(diff[:maxDiffSize], ""), true
	}
	return toCommit(commit), diff, truncated, nil
}

// NewCommits räknar commits som finns i newHash men inte i oldHash, och
// ger rubriken på den senaste. oldHash är tom för en ny gren.
func (s *Store) NewCommits(projectID int64, oldHash, newHash string) (count int, subject string, err error) {
	r, err := s.open(projectID)
	if err != nil {
		return 0, "", err
	}
	known := map[plumbing.Hash]bool{}
	if plumbing.IsHash(oldHash) && !plumbing.NewHash(oldHash).IsZero() {
		iter, err := r.Log(&git.LogOptions{From: plumbing.NewHash(oldHash)})
		if err == nil {
			iter.ForEach(func(c *object.Commit) error {
				known[c.Hash] = true
				if len(known) >= maxWalk {
					return storer.ErrStop
				}
				return nil
			})
			iter.Close()
		}
	}
	iter, err := r.Log(&git.LogOptions{From: plumbing.NewHash(newHash), Order: git.LogOrderCommitterTime})
	if err != nil {
		return 0, "", err
	}
	defer iter.Close()
	walked := 0
	err = iter.ForEach(func(c *object.Commit) error {
		if walked++; walked > maxWalk {
			return storer.ErrStop
		}
		if known[c.Hash] {
			return nil
		}
		if count == 0 {
			subject = toCommit(c).Subject
		}
		count++
		return nil
	})
	return count, subject, err
}
