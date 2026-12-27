package repo

import (
	"context"
	"errors"
	"sort"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
)

// SyncState är hur en gren här förhåller sig till samma gren på andra
// sidan, efter en hämtning eller sändning.
type SyncState int

const (
	SyncSame     SyncState = iota // lika på båda sidor
	SyncNew                       // grenen fanns inte på mottagarsidan och skapades
	SyncUpdated                   // mottagarsidan flyttades fram
	SyncAhead                     // mottagarsidan har commits som avsändaren saknar
	SyncDiverged                  // båda sidor har egna commits
)

// BranchSync är vad som hände med en gren.
type BranchSync struct {
	Branch  string
	State   SyncState
	Commits int    // nya commits på mottagarsidan, för SyncNew och SyncUpdated
	Subject string // den senaste av dem
}

// Remote är ett arkiv på en annan server, nått över HTTPS.
type Remote struct {
	URL      string
	Username string
	Password string // en token; lämnar aldrig processen annat än till servern
}

func (rm Remote) open(r *git.Repository) (*git.Remote, transport.AuthMethod) {
	remote := git.NewRemote(r.Storer, &config.RemoteConfig{Name: "github", URLs: []string{rm.URL}})
	return remote, &githttp.BasicAuth{Username: rm.Username, Password: rm.Password}
}

// heads frågar andra sidan vilka grenar den har.
func (rm Remote) heads(ctx context.Context, r *git.Repository) (map[string]plumbing.Hash, error) {
	remote, auth := rm.open(r)
	refs, err := remote.ListContext(ctx, &git.ListOptions{Auth: auth})
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return map[string]plumbing.Hash{}, nil
	}
	if err != nil {
		return nil, remoteError(err)
	}
	heads := map[string]plumbing.Hash{}
	for _, ref := range refs {
		if ref.Type() == plumbing.HashReference && ref.Name().IsBranch() {
			heads[ref.Name().Short()] = ref.Hash()
		}
	}
	return heads, nil
}

var (
	ErrRemoteAuth     = errors.New("andra sidan godtar inte din token, eller så räcker inte dess behörighet")
	ErrRemoteNotFound = errors.New("arkivet finns inte på andra sidan, eller så ser din token det inte")
	ErrRemote         = errors.New("det gick inte att nå andra sidan")
)

// remoteError översätter fel från nätet. Det ursprungliga felet visas
// inte för användaren: det kan innehålla adresser och svar från servern.
func remoteError(err error) error {
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed):
		return ErrRemoteAuth
	case errors.Is(err, transport.ErrRepositoryNotFound):
		return ErrRemoteNotFound
	}
	return errors.Join(ErrRemote, err)
}

// relation jämför två commits i arkivet.
func relation(r *git.Repository, from, to plumbing.Hash) (SyncState, error) {
	if from == to {
		return SyncSame, nil
	}
	a, err := r.CommitObject(from)
	if err != nil {
		return 0, err
	}
	b, err := r.CommitObject(to)
	if err != nil {
		return 0, err
	}
	if ok, err := a.IsAncestor(b); err != nil || ok {
		return SyncUpdated, err // to ligger före from
	}
	if ok, err := b.IsAncestor(a); err != nil || ok {
		return SyncAhead, err
	}
	return SyncDiverged, nil
}

// Fetch hämtar andra sidans grenar. En gren som saknas här skapas, och
// en som bara ligger efter flyttas fram. Har grenen här egna commits
// rörs den inte: då får man slå ihop dem med git och skicka.
func (s *Store) Fetch(ctx context.Context, projectID int64, rm Remote) ([]BranchSync, error) {
	r, err := s.open(projectID)
	if err != nil {
		return nil, err
	}
	heads, err := rm.heads(ctx, r)
	if err != nil {
		return nil, err
	}
	if len(heads) > 0 {
		remote, auth := rm.open(r)
		err = remote.FetchContext(ctx, &git.FetchOptions{RemoteName: "github",
			RefSpecs: []config.RefSpec{"+refs/heads/*:refs/remotes/github/*"}, Auth: auth, Tags: git.NoTags,
		})
		if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
			return nil, remoteError(err)
		}
	}
	var result []BranchSync
	for branch, theirs := range heads {
		name := plumbing.NewBranchReferenceName(branch)
		if strings.Contains(branch, "..") || name.Validate() != nil {
			continue
		}
		sync := BranchSync{Branch: branch}
		old, err := r.Reference(name, false)
		switch {
		case errors.Is(err, plumbing.ErrReferenceNotFound):
			sync.State, old = SyncNew, nil
		case err != nil:
			return nil, err
		default:
			if sync.State, err = relation(r, old.Hash(), theirs); err != nil {
				return nil, err
			}
		}
		if sync.State == SyncNew || sync.State == SyncUpdated {
			from := ""
			if old != nil {
				from = old.Hash().String()
			}
			sync.Commits, sync.Subject, _ = s.NewCommits(projectID, from, theirs.String())
			// Flyttas bara om grenen står kvar där den stod: någon kan
			// ha sparat eller skickat under tiden.
			if err := r.Storer.CheckAndSetReference(plumbing.NewHashReference(name, theirs), old); err != nil {
				return nil, ErrBusy
			}
		}
		result = append(result, sync)
	}
	if _, err := r.Reference(plumbing.HEAD, true); err != nil && len(heads) > 0 {
		// Arkivet var tomt. Låt HEAD peka på en gren som finns.
		if _, ok := heads[DefaultBranch]; !ok {
			for branch := range heads {
				r.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName(branch)))
				break
			}
		}
	}
	sortSync(result)
	return result, nil
}

// Push skickar grenarna här till andra sidan, utan att tvinga. En gren
// där andra sidan har commits som saknas här skickas inte.
func (s *Store) Push(ctx context.Context, projectID int64, rm Remote) ([]BranchSync, error) {
	r, err := s.open(projectID)
	if err != nil {
		return nil, err
	}
	heads, err := rm.heads(ctx, r)
	if err != nil {
		return nil, err
	}
	branches, err := s.Branches(projectID)
	if err != nil {
		return nil, err
	}
	var result []BranchSync
	var specs []config.RefSpec
	for _, branch := range branches {
		name := plumbing.NewBranchReferenceName(branch)
		ours, err := r.Reference(name, true)
		if err != nil {
			return nil, err
		}
		sync := BranchSync{Branch: branch}
		theirs, exists := heads[branch]
		switch {
		case !exists:
			sync.State = SyncNew
			sync.Commits, sync.Subject, _ = s.NewCommits(projectID, "", ours.Hash().String())
		case !s.has(r, theirs):
			sync.State = SyncAhead // de har något vi aldrig har hämtat
		default:
			if sync.State, err = relation(r, theirs, ours.Hash()); err != nil {
				return nil, err
			}
			if sync.State == SyncUpdated {
				sync.Commits, sync.Subject, _ = s.NewCommits(projectID, theirs.String(), ours.Hash().String())
			}
		}
		if sync.State == SyncNew || sync.State == SyncUpdated {
			specs = append(specs, config.RefSpec(name+":"+name))
		}
		result = append(result, sync)
	}
	if len(specs) > 0 {
		remote, auth := rm.open(r)
		err := remote.PushContext(ctx, &git.PushOptions{RemoteName: "github", RefSpecs: specs, Auth: auth})
		if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
			return nil, remoteError(err)
		}
	}
	sortSync(result)
	return result, nil
}

func (s *Store) has(r *git.Repository, hash plumbing.Hash) bool {
	_, err := r.CommitObject(hash)
	return err == nil
}

func sortSync(list []BranchSync) {
	sort.Slice(list, func(i, j int) bool { return list[i].Branch < list[j].Branch })
}
