package core

import (
	"database/sql"
	"fmt"
	"strings"

	"kodbox/internal/sanitize"
)

// Bevakningen av GitHub görs av servern men i ägarens namn: med ägarens
// token, och bara så länge ägaren själv får använda GitHub. Raderna i
// kanalen kommer från servern, se KindGitHub.

const (
	gitHubNewsBranches = 5  // rader i kanalen per hämtning
	gitHubNewsCommits  = 8  // commits som listas per gren
	gitHubNewsBranch   = 60 // tecken av grenens namn
)

// GitHubCommit är en commit så som den visas i kanalen.
type GitHubCommit struct{ Short, Subject, Author string }

// GitHubNews är det som är nytt på en gren hos GitHub.
type GitHubNews struct {
	Branch   string
	Count    int            // alla nya commits
	Commits  []GitHubCommit // de senaste av dem, nyast först
	Diverged bool           // grenen här har egna ändringar och flyttades inte
}

// WatchedProject är ett projekt vars arkiv på GitHub bevakas.
type WatchedProject struct {
	ProjectID int64
	OwnerID   int64
	Problem   string // felet som är sparat sedan sist
}

// SetGitHubWatch slår på eller av bevakningen. Bara för ägaren, vars
// token används.
func (c *Core) SetGitHubWatch(actorID, projectID int64, on bool) error {
	if on {
		if _, _, _, err := c.GitHubAccess(actorID, projectID, true); err != nil {
			return err
		}
	}
	err := c.inTx(func(tx *sql.Tx) error {
		if _, _, err := c.owner(tx, actorID, projectID); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE projects SET github_watch = ?, github_watch_error = '' WHERE id = ?`, on, projectID)
		return err
	})
	if err == nil {
		c.opts.Notifier.ChannelsChanged()
	}
	return err
}

// GitHubWatched ger alla projekt som servern ska bevaka.
func (c *Core) GitHubWatched() ([]WatchedProject, error) {
	if !c.opts.GitHub {
		return nil, nil
	}
	rows, err := c.db.Query(`
		SELECT p.id, m.account_id, p.github_watch_error
		FROM projects p JOIN project_members m ON m.project_id = p.id AND m.role = 'owner'
		WHERE p.github_watch = 1 AND p.github_repo <> '' ORDER BY p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []WatchedProject
	for rows.Next() {
		var w WatchedProject
		if err := rows.Scan(&w.ProjectID, &w.OwnerID, &w.Problem); err != nil {
			return nil, err
		}
		list = append(list, w)
	}
	return list, rows.Err()
}

// PostGitHubNews skriver det nya i projektets kanal, en rad per gren. Är
// projektet inte bevakat, eller har det bytt arkiv under tiden, skrivs
// inget. actorID är den som hämtade.
func (c *Core) PostGitHubNews(actorID, projectID int64, repo string, news []GitHubNews) error {
	_, p, err := c.member(c.db, actorID, projectID)
	if err != nil {
		return err
	}
	if !p.Role.CanWrite() {
		return ErrReadOnly
	}
	if !p.GitHubWatch || p.GitHubRepo != repo || p.ChannelID == 0 {
		return nil
	}
	for i, n := range news {
		if i == gitHubNewsBranches {
			body := fmt.Sprintf("nya commits på %d grenar till", len(news)-i)
			if len(news)-i == 1 {
				body = "nya commits på 1 gren till"
			}
			_, err := c.post(actorID, p.ChannelID, KindGitHub, body, "", nil)
			return err
		}
		branch := []rune(sanitize.Line(n.Branch))
		if len(branch) > gitHubNewsBranch {
			branch = append(branch[:gitHubNewsBranch], '…')
		}
		body := fmt.Sprintf("%d nya commits på %s", n.Count, string(branch))
		if n.Count == 1 {
			body = "1 ny commit på " + string(branch)
		}
		if _, err := c.post(actorID, p.ChannelID, KindGitHub, body, gitHubDetail(n), nil); err != nil {
			return err
		}
	}
	return nil
}

func gitHubDetail(n GitHubNews) string {
	var lines []string
	shown := n.Commits[:min(len(n.Commits), gitHubNewsCommits)]
	for _, commit := range shown {
		line := sanitize.Line(commit.Short) + " " + sanitize.Line(commit.Subject)
		if author := sanitize.Line(commit.Author); author != "" {
			line += " · " + author
		}
		if r := []rune(line); len(r) > runDetailCols {
			line = string(r[:runDetailCols]) + "…"
		}
		lines = append(lines, line)
	}
	if more := n.Count - len(shown); more > 0 {
		lines = append(lines, fmt.Sprintf("… och %d till", more))
	}
	if n.Diverged {
		lines = append(lines, "Grenen här har egna ändringar och är inte uppdaterad: slå ihop med git.")
	}
	return strings.Join(lines, "\n")
}

// SetGitHubWatchProblem sparar varför bevakningen inte fungerar, så att
// det syns i projektet. Ett nytt fel sägs också en gång i kanalen. Tom
// problem betyder att den fungerar igen.
func (c *Core) SetGitHubWatchProblem(w WatchedProject, problem string) error {
	problem = sanitize.Line(problem)
	if problem == w.Problem {
		return nil
	}
	res, err := c.db.Exec(`UPDATE projects SET github_watch_error = ? WHERE id = ? AND github_watch = 1`, problem, w.ProjectID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil // avslagen under tiden
	}
	c.opts.Notifier.ChannelsChanged()
	if problem == "" || w.Problem != "" {
		return nil
	}
	_, p, err := c.member(c.db, w.OwnerID, w.ProjectID)
	if err != nil {
		return err
	}
	_, err = c.post(w.OwnerID, p.ChannelID, KindGitHub, "bevakningen fungerar inte: "+problem, "", nil)
	return err
}
