package repo

import (
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

var (
	// ErrChanged: filen har ändrats i arkivet sedan den öppnades.
	ErrChanged  = errors.New("filen har ändrats i arkivet sedan den öppnades")
	ErrNoChange = errors.New("inget har ändrats")
	ErrBadPath  = errors.New("ogiltigt filnamn")
	ErrIsDir    = errors.New("det finns redan en mapp eller fil med det namnet i vägen")
	ErrBusy     = errors.New("någon annan skickade kod samtidigt, försök igen")
)

// Change är en ändring av en enda fil, som blir en commit.
type Change struct {
	Branch  string
	Path    string
	Content string

	// Base är filens hash när redigeringen började, tom för en ny fil.
	// Har filen en annan hash i arkivet nu nekas ändringen med
	// ErrChanged, om inte Force är satt.
	Base  string
	Force bool

	Author  string // namn
	Email   string
	Message string
	When    time.Time
}

// CleanFilePath kontrollerar en sökväg till en fil i arkivet och ger
// den i ren form.
func CleanFilePath(name string) (string, error) {
	clean, err := cleanPath(name)
	if err != nil || clean == "" || clean != strings.Trim(name, "/") || len(clean) > 400 {
		return "", ErrBadPath
	}
	parts := strings.Split(clean, "/")
	if len(parts) > 20 {
		return "", ErrBadPath
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git") || len(part) > 200 ||
			strings.ContainsFunc(part, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' }) {
			return "", ErrBadPath
		}
	}
	return clean, nil
}

// WriteFile lägger en commit på grenen där filen har det nya innehållet.
// I ett tomt arkiv skapas grenen. Svaret är den nya commiten och filens
// nya hash.
func (s *Store) WriteFile(projectID int64, ch Change) (commit, blob string, err error) {
	name, err := CleanFilePath(ch.Path)
	if err != nil {
		return "", "", err
	}
	r, err := s.open(projectID)
	if err != nil {
		return "", "", err
	}
	refName := plumbing.NewBranchReferenceName(ch.Branch)
	if err := refName.Validate(); err != nil || ch.Branch == "" {
		return "", "", ErrNotFound
	}
	var parents []plumbing.Hash
	root := plumbing.ZeroHash
	oldRef, err := r.Reference(refName, false)
	switch {
	case err == nil:
		head, err := r.CommitObject(oldRef.Hash())
		if err != nil {
			return "", "", err
		}
		parents, root = []plumbing.Hash{head.Hash}, head.TreeHash
	case errors.Is(err, plumbing.ErrReferenceNotFound):
		// En ny gren får bara skapas här i ett tomt arkiv.
		if branches, _ := s.Branches(projectID); len(branches) > 0 {
			return "", "", ErrNotFound
		}
		oldRef = nil
	default:
		return "", "", err
	}

	store := func(encode func(plumbing.EncodedObject) error) (plumbing.Hash, error) {
		obj := r.Storer.NewEncodedObject()
		if err := encode(obj); err != nil {
			return plumbing.ZeroHash, err
		}
		return r.Storer.SetEncodedObject(obj)
	}
	blobHash, err := store(func(obj plumbing.EncodedObject) error {
		obj.SetType(plumbing.BlobObject)
		w, err := obj.Writer()
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(ch.Content)); err != nil {
			return err
		}
		return w.Close()
	})
	if err != nil {
		return "", "", err
	}

	// put byter ut filen i trädet och ger det nya trädets hash. Träden
	// längs vägen skrivs om, resten av arkivet pekas ut som förut.
	var put func(tree plumbing.Hash, parts []string) (plumbing.Hash, error)
	put = func(treeHash plumbing.Hash, parts []string) (plumbing.Hash, error) {
		tree := &object.Tree{}
		if !treeHash.IsZero() {
			if tree, err = r.TreeObject(treeHash); err != nil {
				return plumbing.ZeroHash, err
			}
		}
		entries := append([]object.TreeEntry(nil), tree.Entries...)
		at := -1
		for i, e := range entries {
			if e.Name == parts[0] {
				at = i
			}
		}
		entry := object.TreeEntry{Name: parts[0], Mode: filemode.Regular, Hash: blobHash}
		if len(parts) == 1 {
			current := ""
			if at >= 0 {
				if !entries[at].Mode.IsFile() {
					return plumbing.ZeroHash, ErrIsDir
				}
				entry.Mode = entries[at].Mode // behåll till exempel körbar
				current = entries[at].Hash.String()
			}
			if current != ch.Base && !ch.Force {
				return plumbing.ZeroHash, ErrChanged
			}
			if current == blobHash.String() {
				return plumbing.ZeroHash, ErrNoChange
			}
		} else {
			sub := plumbing.ZeroHash
			if at >= 0 {
				if entries[at].Mode != filemode.Dir {
					return plumbing.ZeroHash, ErrIsDir
				}
				sub = entries[at].Hash
			}
			entry.Mode = filemode.Dir
			if entry.Hash, err = put(sub, parts[1:]); err != nil {
				return plumbing.ZeroHash, err
			}
		}
		if at >= 0 {
			entries[at] = entry
		} else {
			entries = append(entries, entry)
		}
		sort.Sort(object.TreeEntrySorter(entries))
		return store((&object.Tree{Entries: entries}).Encode)
	}
	newRoot, err := put(root, strings.Split(name, "/"))
	if err != nil {
		return "", "", err
	}

	sig := object.Signature{Name: ch.Author, Email: ch.Email, When: ch.When}
	c := &object.Commit{Author: sig, Committer: sig, Message: ch.Message, TreeHash: newRoot, ParentHashes: parents}
	commitHash, err := store(c.Encode)
	if err != nil {
		return "", "", err
	}
	// Grenen flyttas bara om den står kvar där vi utgick från. Har någon
	// hunnit skicka kod emellan får den som sparar försöka igen.
	if err := r.Storer.CheckAndSetReference(plumbing.NewHashReference(refName, commitHash), oldRef); err != nil {
		return "", "", ErrBusy
	}
	if oldRef == nil {
		// Peka ut den nya grenen som arkivets huvudgren om den förra saknas.
		if head, err := r.Reference(plumbing.HEAD, false); err == nil && head.Type() == plumbing.SymbolicReference {
			if _, err := r.Reference(head.Target(), false); err != nil {
				r.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, refName))
			}
		}
	}
	return commitHash.String(), blobHash.String(), nil
}
