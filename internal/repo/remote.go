package repo

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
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

	// Fresh är, efter en hämtning, de commits som varken fanns här eller
	// sågs hos andra sidan förra gången, nyast först och högst maxFresh.
	// En commit på flera grenar räknas bara på den första. De finns med
	// även när grenen här inte kunde flyttas fram.
	Fresh      []Commit
	FreshCount int
}

const maxFresh = 20

// trackingPrefix är var andra sidans grenar sparas vid en hämtning.
const trackingPrefix = "refs/remotes/github/"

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
//
// Med ErrBusy, när en gren ändrades under tiden, följer resultatet med:
// det som är nytt hos andra sidan sägs bara en gång.
func (s *Store) Fetch(ctx context.Context, projectID int64, rm Remote) ([]BranchSync, error) {
	r, err := s.open(projectID)
	if err != nil {
		return nil, err
	}
	done, err := s.lockFetch(ctx, projectID)
	if err != nil {
		return nil, err
	}
	defer done()
	heads, err := rm.heads(ctx, r)
	if err != nil {
		return nil, err
	}
	known, err := knownCommits(r)
	if err != nil {
		return nil, err
	}
	if len(heads) > 0 {
		remote, auth := rm.open(r)
		err = remote.FetchContext(ctx, &git.FetchOptions{RemoteName: "github",
			RefSpecs: []config.RefSpec{"+refs/heads/*:" + trackingPrefix + "*"}, Auth: auth, Tags: git.NoTags,
		})
		if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
			return nil, remoteError(err)
		}
	}
	// Huvudgrenen först, så att gemensamma commits räknas på den.
	branches := slices.Sorted(maps.Keys(heads))
	if i := slices.Index(branches, DefaultBranch); i > 0 {
		branches = slices.Insert(slices.Delete(branches, i, i+1), 0, DefaultBranch)
	}
	var result []BranchSync
	busy := false
	for _, branch := range branches {
		theirs := heads[branch]
		name := plumbing.NewBranchReferenceName(branch)
		if strings.Contains(branch, "..") || name.Validate() != nil {
			continue
		}
		sync := BranchSync{Branch: branch}
		if sync.Fresh, sync.FreshCount, err = freshCommits(r, theirs, known); err != nil {
			return nil, err
		}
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
				busy = true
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
	if busy {
		return result, ErrBusy
	}
	return result, nil
}

// lockFetch väntar tills ingen annan hämtar till projektet. Två samtidiga
// hämtningar skulle båda se samma commits som nya.
func (s *Store) lockFetch(ctx context.Context, projectID int64) (unlock func(), err error) {
	s.mu.Lock()
	lock := s.fetching[projectID]
	if lock == nil {
		lock = make(chan struct{}, 1)
		s.fetching[projectID] = lock
	}
	s.mu.Unlock()
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// knownCommits är de commits som finns på grenarna här och på andra
// sidans grenar så som de sågs sist, de senaste maxWalk från varje.
func knownCommits(r *git.Repository) (map[plumbing.Hash]bool, error) {
	refs, err := r.References()
	if err != nil {
		return nil, err
	}
	known := map[plumbing.Hash]bool{}
	err = refs.ForEach(func(ref *plumbing.Reference) error {
		if ref.Type() != plumbing.HashReference || !(ref.Name().IsBranch() || strings.HasPrefix(ref.Name().String(), trackingPrefix)) {
			return nil
		}
		_, _, err := walkNew(r, ref.Hash(), known, 0)
		return err
	})
	return known, err
}

// freshCommits ger de commits från head som inte är kända, och gör dem
// kända.
func freshCommits(r *git.Repository, head plumbing.Hash, known map[plumbing.Hash]bool) ([]Commit, int, error) {
	return walkNew(r, head, known, maxFresh)
}

// walkNew går bakåt från head tills allt är känt eller maxWalk commits är
// passerade, och lägger det den ser i known. Högst keep av dem ges
// tillbaka.
func walkNew(r *git.Repository, head plumbing.Hash, known map[plumbing.Hash]bool, keep int) (list []Commit, count int, err error) {
	if known[head] {
		return nil, 0, nil
	}
	start, err := r.CommitObject(head)
	if err != nil {
		return nil, 0, err
	}
	var seen []plumbing.Hash
	iter := object.NewCommitIterCTime(start, known, nil)
	defer iter.Close()
	err = iter.ForEach(func(c *object.Commit) error {
		if len(seen) >= maxWalk {
			return storer.ErrStop
		}
		seen = append(seen, c.Hash)
		if len(list) < keep {
			list = append(list, toCommit(c))
		}
		return nil
	})
	// Först nu: iteratorn läser known medan den går.
	for _, hash := range seen {
		known[hash] = true
	}
	return list, len(seen), err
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
