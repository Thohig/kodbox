// Package ghwatch bevakar projektens arkiv på GitHub: hämtar med jämna
// mellanrum och skriver nya commits i projektets kanal.
package ghwatch

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"kodbox/internal/core"
	"kodbox/internal/github"
	"kodbox/internal/repo"
)

const (
	// Every är hur ofta GitHub tillfrågas.
	Every = 5 * time.Minute

	fetchTimeout = 2 * time.Minute
	maxSkip      = 12 // efter upprepade fel frågas det var tolfte gång, alltså varje timme
)

type Watcher struct {
	Core     *core.Core
	Repos    *repo.Store
	GitHub   *github.Client
	MaxBytes int64 // större projekt hämtas inte, 0 = ingen gräns
	Log      *slog.Logger

	failed map[int64]*failure
}

// failure är ett projekt där hämtningen inte gick.
type failure struct {
	times   int
	skip    int  // rundor kvar att hoppa över
	problem bool // felet är sparat i projektet
}

// Run bevakar tills ctx avbryts.
func (w *Watcher) Run(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			w.Round(ctx)
		}
	}
}

// Round frågar GitHub en gång för varje bevakat projekt.
func (w *Watcher) Round(ctx context.Context) {
	projects, err := w.Core.GitHubWatched()
	if err != nil {
		w.Log.Error("github: bevakade projekt", "fel", err)
		return
	}
	failed := map[int64]*failure{} // projekt som inte längre bevakas glöms
	for _, p := range projects {
		if ctx.Err() != nil {
			return
		}
		f := w.failed[p.ProjectID]
		if f != nil && f.problem && p.Problem == "" {
			f = nil // ägaren har bytt token eller slagit på igen
		}
		if f != nil && f.skip > 0 {
			f.skip--
			failed[p.ProjectID] = f
			continue
		}
		problem, err := w.check(ctx, p)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			problem = ""
		}
		if err == nil || problem != "" {
			if err := w.Core.SetGitHubWatchProblem(p, problem); err != nil {
				w.Log.Warn("github: anteckna bevakningens läge", "projekt", p.ProjectID, "fel", err)
			}
		}
		if err != nil {
			w.Log.Warn("github: bevakning", "projekt", p.ProjectID, "fel", err)
			if f == nil {
				f = &failure{}
			}
			f.times++
			f.skip = min(1<<min(f.times-1, 10), maxSkip) - 1
			f.problem = problem != "" || p.Problem != ""
			failed[p.ProjectID] = f
		}
	}
	w.failed = failed
}

var errTooBig = errors.New("projektet är större än serverns gräns")

// check hämtar ett projekt. problem är felet så som medlemmarna får se
// det, tomt när det är något tillfälligt som inte är deras sak.
func (w *Watcher) check(ctx context.Context, p core.WatchedProject) (problem string, err error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	_, project, token, err := w.Core.GitHubAccess(p.OwnerID, p.ProjectID, true)
	if err != nil {
		return "ägaren saknar token eller rätt att använda GitHub", err
	}
	if w.MaxBytes > 0 {
		if size, err := w.Repos.Size(p.ProjectID); err != nil {
			return "", err
		} else if size > w.MaxBytes {
			return errTooBig.Error(), errTooBig
		}
	}
	who, _ := w.Core.GitHubIdentityOf(p.OwnerID)
	result, err := w.Repos.Fetch(ctx, p.ProjectID, repo.Remote{URL: w.GitHub.GitURL(project.GitHubRepo), Username: who.Login, Password: token})
	if newsErr := Announce(w.Core, p.OwnerID, p.ProjectID, project.GitHubRepo, result); newsErr != nil {
		w.Log.Error("github: skriva i kanalen", "projekt", p.ProjectID, "fel", newsErr)
	}
	switch {
	case errors.Is(err, repo.ErrRemoteAuth):
		return "GitHub godtar inte ägarens token", err
	case errors.Is(err, repo.ErrRemoteNotFound):
		return "arkivet finns inte, eller så ser ägarens token det inte", err
	}
	return "", err
}

// Announce skriver det som en hämtning förde med sig i projektets kanal,
// om projektet är bevakat. Används även när en medlem hämtar själv:
// bevakningen ser sedan inget nytt i de commits som redan är hämtade.
func Announce(c *core.Core, actorID, projectID int64, gitHubRepo string, result []repo.BranchSync) error {
	var news []core.GitHubNews
	for _, s := range result {
		if s.FreshCount == 0 {
			continue
		}
		n := core.GitHubNews{Branch: s.Branch, Count: s.FreshCount, Diverged: s.State == repo.SyncDiverged}
		for _, commit := range s.Fresh {
			n.Commits = append(n.Commits, core.GitHubCommit{Short: commit.Short(), Subject: commit.Subject, Author: commit.Author})
		}
		news = append(news, n)
	}
	if len(news) == 0 {
		return nil
	}
	return c.PostGitHubNews(actorID, projectID, gitHubRepo, news)
}
