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

// Seed lägger en första commit med de givna filerna i ett tomt arkiv.
// Filerna ligger alla i roten; namn med snedstreck godkänns inte.
func (s *Store) Seed(projectID int64, files map[string]string, author, message string, when time.Time) error {
	r, err := s.open(projectID)
	if err != nil {
		return err
	}
	if branches, _ := s.Branches(projectID); len(branches) > 0 {
		return errors.New("arkivet är inte tomt")
	}
	names := make([]string, 0, len(files))
	for name := range files {
		if name == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
			return errors.New("ogiltigt filnamn: " + name)
		}
		names = append(names, name)
	}
	sort.Strings(names)

	store := func(encode func(plumbing.EncodedObject) error) (plumbing.Hash, error) {
		obj := r.Storer.NewEncodedObject()
		if err := encode(obj); err != nil {
			return plumbing.ZeroHash, err
		}
		return r.Storer.SetEncodedObject(obj)
	}
	tree := &object.Tree{}
	for _, name := range names {
		hash, err := store(func(obj plumbing.EncodedObject) error {
			obj.SetType(plumbing.BlobObject)
			w, err := obj.Writer()
			if err != nil {
				return err
			}
			if _, err := w.Write([]byte(files[name])); err != nil {
				return err
			}
			return w.Close()
		})
		if err != nil {
			return err
		}
		tree.Entries = append(tree.Entries, object.TreeEntry{Name: name, Mode: filemode.Regular, Hash: hash})
	}
	treeHash, err := store(tree.Encode)
	if err != nil {
		return err
	}
	sig := object.Signature{Name: author, Email: "kodbox@localhost", When: when}
	commit := &object.Commit{Author: sig, Committer: sig, Message: message, TreeHash: treeHash}
	commitHash, err := store(commit.Encode)
	if err != nil {
		return err
	}
	return r.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName(DefaultBranch), commitHash))
}
