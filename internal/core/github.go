package core

import (
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// GitHub-kopplingen är valfri på tre nivåer: servern (Options.GitHub),
// medlemmen (funktionen GitHub och en egen token) och projektet (ägaren
// kopplar det till ett arkiv). Allt som görs mot GitHub görs med den
// handlande medlemmens egen token.

var (
	ErrGitHubOff       = errors.New("GitHub-kopplingen är inte påslagen på den här servern")
	ErrNotConnected    = errors.New("projektet är inte kopplat till GitHub")
	ErrBadGitHubRepo   = errors.New("skriv arkivet som ägare/namn, till exempel thohig/kodbox")
	ErrNoGitHubToken   = errors.New("du har inte lagt in någon GitHub-token")
	gitHubRepoPattern  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)
	gitHubLoginPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
)

// CleanGitHubRepo tar "ägare/namn" eller en adress till arkivet och ger
// "ägare/namn".
func CleanGitHubRepo(s string) (string, error) {
	s = strings.TrimSpace(s)
	for _, prefix := range []string{"https://github.com/", "http://github.com/", "github.com/", "git@github.com:"} {
		if rest, ok := strings.CutPrefix(s, prefix); ok {
			s = rest
			break
		}
	}
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	_, name, _ := strings.Cut(s, "/")
	if !gitHubRepoPattern.MatchString(s) || name == "." || name == ".." {
		return "", ErrBadGitHubRepo
	}
	return s, nil
}

// gitHubUser kontrollerar att GitHub är påslaget på servern och för
// aktören.
func (c *Core) gitHubUser(q querier, actorID int64) (Account, error) {
	a, err := c.allowed(q, actorID, FeatureGitHub)
	if err == nil && !c.opts.GitHub {
		err = ErrGitHubOff
	}
	return a, err
}

// GitHubEnabled säger om aktören kan använda GitHub alls.
func (c *Core) GitHubEnabled(actorID int64) error {
	_, err := c.gitHubUser(c.db, actorID)
	return err
}

// ConnectGitHub kopplar projektet till ett arkiv på GitHub. En tom
// sträng kopplar loss det. Bara för ägaren. Byts arkivet slås
// bevakningen av.
func (c *Core) ConnectGitHub(actorID, projectID int64, repo string) error {
	if repo != "" {
		var err error
		if repo, err = CleanGitHubRepo(repo); err != nil {
			return err
		}
	}
	err := c.inTx(func(tx *sql.Tx) error {
		if _, err := c.gitHubUser(tx, actorID); err != nil {
			return err
		}
		if _, _, err := c.owner(tx, actorID, projectID); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE projects SET github_repo = ?1, github_watch_error = '',
			github_watch = CASE WHEN github_repo = ?1 THEN github_watch ELSE 0 END WHERE id = ?2`, repo, projectID)
		return err
	})
	if err == nil {
		c.opts.Notifier.ChannelsChanged()
	}
	return err
}

// GitHubAccess är kontrollen före varje åtgärd mot GitHub i ett
// projekt. Den ger projektet och aktörens egen token. write kräver
// skrivrätt i projektet: det gäller allt som ändrar koden här eller där.
func (c *Core) GitHubAccess(actorID, projectID int64, write bool) (Account, Project, string, error) {
	a, err := c.gitHubUser(c.db, actorID)
	if err != nil {
		return a, Project{}, "", err
	}
	_, p, err := c.member(c.db, actorID, projectID)
	switch {
	case err != nil:
		return a, p, "", err
	case write && !p.Role.CanWrite():
		return a, p, "", ErrReadOnly
	case p.GitHubRepo == "":
		return a, p, "", ErrNotConnected
	}
	token, err := c.Secret(actorID, SecretGitHub)
	if errors.Is(err, ErrNoSecret) {
		err = ErrNoGitHubToken
	}
	return a, p, token, err
}

// GitHubIdentity är vem ett konto är på GitHub.
type GitHubIdentity struct {
	Login  string
	UserID int64
}

// Email är adressen GitHub känner igen som kontots, utan att visa någon
// riktig adress.
func (g GitHubIdentity) Email() string {
	return strconv.FormatInt(g.UserID, 10) + "+" + g.Login + "@users.noreply.github.com"
}

// SetGitHubToken lagrar aktörens token tillsammans med vem GitHub sa
// att den tillhör.
func (c *Core) SetGitHubToken(actorID int64, token string, who GitHubIdentity) error {
	if !gitHubLoginPattern.MatchString(who.Login) || who.UserID <= 0 {
		return ErrBadSecret
	}
	if _, err := c.gitHubUser(c.db, actorID); err != nil {
		return err
	}
	if err := c.SetSecret(actorID, SecretGitHub, token); err != nil {
		return err
	}
	_, err := c.db.Exec(`
		INSERT INTO github_identities (account_id, login, user_id, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (account_id) DO UPDATE SET login = excluded.login, user_id = excluded.user_id, created_at = excluded.created_at`,
		actorID, who.Login, who.UserID, c.unix())
	if err != nil {
		return err
	}
	// En ny token kan vara det som fick bevakningen att sluta fungera.
	_, err = c.db.Exec(`UPDATE projects SET github_watch_error = '' WHERE id IN
		(SELECT project_id FROM project_members WHERE account_id = ? AND role = 'owner')`, actorID)
	return err
}

// GitHubIdentityOf ger vem kontot är på GitHub, om det har lagt in en
// token. Används för författaren i commits, så vilken medlem som helst
// i samma projekt får fråga.
func (c *Core) GitHubIdentityOf(accountID int64) (GitHubIdentity, bool) {
	var g GitHubIdentity
	err := c.db.QueryRow(`SELECT login, user_id FROM github_identities WHERE account_id = ?`, accountID).Scan(&g.Login, &g.UserID)
	return g, err == nil
}

// RecordGitHub antecknar en hämtning från eller sändning till GitHub.
func (c *Core) RecordGitHub(actorID, projectID int64, fetched bool, branch string, commits int, summary string) (ProjectEvent, error) {
	kind := "github.push"
	if fetched {
		kind = "github.fetch"
	}
	return c.recordEvent(actorID, projectID, kind, branch, commits, summary)
}
