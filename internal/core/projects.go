package core

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"kodbox/internal/sanitize"
)

// ProjectRole är vad en medlem får göra i ett projekt.
type ProjectRole string

const (
	ProjectOwner ProjectRole = "owner" // allt, även medlemmar och att ta bort projektet
	ProjectWrite ProjectRole = "write" // läsa och skicka kod
	ProjectRead  ProjectRole = "read"  // läsa kod och vara med i kanalen
)

func (r ProjectRole) CanWrite() bool { return r == ProjectOwner || r == ProjectWrite }

// Label är rollen på svenska.
func (r ProjectRole) Label() string {
	switch r {
	case ProjectOwner:
		return "ägare"
	case ProjectWrite:
		return "skriva"
	}
	return "läsa"
}

type Project struct {
	ID          int64
	Name        string
	Description string
	CreatedAt   time.Time
	Role        ProjectRole // den frågandes roll
	ChannelID   int64
	GitHubRepo  string // "ägare/namn" på GitHub, tom = inte kopplat
	RunCommand  string // det kör-knappen kör, tomt = inget

	GitHubWatch        bool   // servern hämtar själv och skriver nya commits i kanalen
	GitHubWatchProblem string // varför det inte fungerar just nu, tomt = inget känt fel
}

type ProjectMember struct {
	AccountID int64
	Name      string
	Role      ProjectRole
}

// ProjectEvent är något som hänt i ett projekt, till exempel en push.
type ProjectEvent struct {
	ID        int64
	ProjectID int64
	Project   string
	AccountID int64
	Author    string
	Kind      string
	Ref       string
	Commits   int
	Summary   string
	At        time.Time
}

var (
	ErrBadProjectName  = errors.New("projektnamnet ska vara 2–32 tecken: a–z, siffror, - och _, och börja med en bokstav eller siffra")
	ErrProjectLimit    = errors.New("du har redan så många projekt som ett konto får äga")
	ErrMemberLimit     = errors.New("projektet har redan så många medlemmar som ett projekt får ha")
	ErrNotOwner        = errors.New("det där får bara projektets ägare göra")
	ErrReadOnly        = errors.New("du har bara läsrätt i projektet")
	ErrOwnerMustRemain = errors.New("ägaren kan inte lämna eller byta roll, ta bort projektet i stället")
	ErrAlreadyMember   = errors.New("kontot är redan medlem i projektet")
)

// Repos är lagringen av projektens Git-arkiv. Core bestämmer när ett
// arkiv ska finnas, inte hur det lagras.
type Repos interface {
	Create(projectID int64) error
	Delete(projectID int64) error
}

type nopRepos struct{}

func (nopRepos) Create(int64) error { return nil }
func (nopRepos) Delete(int64) error { return nil }

// CleanProjectName kontrollerar ett projektnamn. Namnet används i
// adressen för git clone, så det är snävare än kontonamn.
func CleanProjectName(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if len(name) < 2 || len(name) > 32 {
		return "", ErrBadProjectName
	}
	for i, r := range name {
		letterOrDigit := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if !letterOrDigit && (i == 0 || (r != '-' && r != '_')) {
			return "", ErrBadProjectName
		}
	}
	return name, nil
}

const projectQuery = `
	SELECT p.id, p.name, p.description, p.created_at, m.role, COALESCE(ch.id, 0), p.github_repo, p.run_command,
	       p.github_watch, p.github_watch_error
	FROM projects p
	JOIN project_members m ON m.project_id = p.id AND m.account_id = ?
	LEFT JOIN channels ch ON ch.project_id = p.id `

func scanProject(row interface{ Scan(...any) error }) (Project, error) {
	var p Project
	var created int64
	err := row.Scan(&p.ID, &p.Name, &p.Description, &created, &p.Role, &p.ChannelID, &p.GitHubRepo, &p.RunCommand, &p.GitHubWatch, &p.GitHubWatchProblem)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	p.CreatedAt = time.Unix(created, 0)
	return p, err
}

// member hämtar projektet så som aktören ser det. Den som inte är medlem
// får ErrNotFound: utifrån går det inte att se att projektet finns.
func (c *Core) member(q querier, actorID, projectID int64) (Account, Project, error) {
	a, err := c.allowed(q, actorID, FeatureProjects)
	if err != nil {
		return a, Project{}, err
	}
	p, err := scanProject(q.QueryRow(projectQuery+`WHERE p.id = ?`, actorID, projectID))
	return a, p, err
}

// owner är som member men kräver att aktören äger projektet.
func (c *Core) owner(q querier, actorID, projectID int64) (Account, Project, error) {
	a, p, err := c.member(q, actorID, projectID)
	if err == nil && p.Role != ProjectOwner {
		err = ErrNotOwner
	}
	return a, p, err
}

// projectAudience är kontona som ska få veta vad som händer i projektet.
func (c *Core) projectAudience(q querier, projectID int64) ([]int64, error) {
	rows, err := q.Query(`SELECT account_id FROM project_members WHERE project_id = ?`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{} // aldrig nil: nil betyder alla
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// CreateProject skapar ett projekt med aktören som ägare, ett tomt
// Git-arkiv och en egen kanal med samma namn.
func (c *Core) CreateProject(actorID int64, name, description string) (Project, error) {
	var p Project
	err := c.inTx(func(tx *sql.Tx) error {
		if _, err := c.allowed(tx, actorID, FeatureProjects); err != nil {
			return err
		}
		name, err := CleanProjectName(name)
		if err != nil {
			return err
		}
		var owned int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM project_members WHERE account_id = ? AND role = 'owner'`, actorID).Scan(&owned); err != nil {
			return err
		}
		if owned >= c.opts.ProjectsPerAccount {
			return ErrProjectLimit
		}
		// Projektets kanal heter som projektet, så namnet får inte
		// krocka med vare sig ett projekt eller en kanal.
		var taken bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM projects WHERE name = ?1) OR EXISTS(SELECT 1 FROM channels WHERE name = ?1)`, name).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return ErrNameTaken
		}
		now := c.unix()
		p = Project{Name: name, Description: sanitize.Line(description), CreatedAt: time.Unix(now, 0), Role: ProjectOwner}
		res, err := tx.Exec(`INSERT INTO projects (name, description, created_at) VALUES (?, ?, ?)`, p.Name, p.Description, now)
		if err != nil {
			return err
		}
		p.ID, _ = res.LastInsertId()
		if _, err := tx.Exec(`INSERT INTO project_members (project_id, account_id, role, created_at) VALUES (?, ?, 'owner', ?)`, p.ID, actorID, now); err != nil {
			return err
		}
		res, err = tx.Exec(`INSERT INTO channels (name, topic, created_at, project_id) VALUES (?, ?, ?, ?)`, p.Name, p.Description, now, p.ID)
		if err != nil {
			return err
		}
		p.ChannelID, _ = res.LastInsertId()
		// Sist, så att ett fel här rullar tillbaka allt ovan.
		return c.opts.Repos.Create(p.ID)
	})
	if err == nil {
		c.opts.Notifier.ChannelsChanged()
	}
	return p, err
}

// Projects listar projekten aktören är medlem i, i namnordning.
func (c *Core) Projects(actorID int64) ([]Project, error) {
	if _, err := c.allowed(c.db, actorID, FeatureProjects); err != nil {
		return nil, err
	}
	rows, err := c.db.Query(projectQuery+`ORDER BY p.name`, actorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// Project hämtar ett projekt aktören är medlem i.
func (c *Core) Project(actorID, projectID int64) (Project, error) {
	_, p, err := c.member(c.db, actorID, projectID)
	return p, err
}

// ProjectByName är som Project men letar på namnet, som i git clone.
func (c *Core) ProjectByName(actorID int64, name string) (Project, error) {
	if _, err := c.allowed(c.db, actorID, FeatureProjects); err != nil {
		return Project{}, err
	}
	return scanProject(c.db.QueryRow(projectQuery+`WHERE p.name = ?`, actorID, strings.ToLower(name)))
}

// ProjectMembers listar projektets medlemmar: ägaren först, sedan i
// namnordning.
func (c *Core) ProjectMembers(actorID, projectID int64) ([]ProjectMember, error) {
	if _, _, err := c.member(c.db, actorID, projectID); err != nil {
		return nil, err
	}
	rows, err := c.db.Query(`
		SELECT a.id, a.name, m.role FROM project_members m JOIN accounts a ON a.id = m.account_id
		WHERE m.project_id = ? ORDER BY m.role <> 'owner', a.name_key`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []ProjectMember
	for rows.Next() {
		var m ProjectMember
		if err := rows.Scan(&m.AccountID, &m.Name, &m.Role); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

func validMemberRole(role ProjectRole) bool { return role == ProjectWrite || role == ProjectRead }

// AddProjectMember lägger till ett konto i projektet. Bara för ägaren.
// Kontot anges med namn och måste självt ha projekt påslaget.
func (c *Core) AddProjectMember(actorID, projectID int64, accountName string, role ProjectRole) error {
	err := c.inTx(func(tx *sql.Tx) error {
		if _, _, err := c.owner(tx, actorID, projectID); err != nil {
			return err
		}
		if !validMemberRole(role) {
			return ErrNotFound
		}
		_, key, err := CleanName(accountName)
		if err != nil {
			return ErrNotFound
		}
		target, err := scanAccount(tx.QueryRow(`SELECT `+accountColumns+` FROM accounts WHERE name_key = ?`, key))
		if err != nil {
			return err
		}
		if on, err := c.enabled(tx, target.ID, FeatureProjects); err != nil || !on || target.Disabled {
			return ErrNotFound // säg inget om varför kontot inte går att lägga till
		}
		var count int
		var already bool
		if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(account_id = ?), 0) FROM project_members WHERE project_id = ?`, target.ID, projectID).Scan(&count, &already); err != nil {
			return err
		}
		if already {
			return ErrAlreadyMember
		}
		if count >= c.opts.MembersPerProject {
			return ErrMemberLimit
		}
		_, err = tx.Exec(`INSERT INTO project_members (project_id, account_id, role, created_at) VALUES (?, ?, ?, ?)`, projectID, target.ID, role, c.unix())
		return err
	})
	if err == nil {
		c.opts.Notifier.ChannelsChanged()
	}
	return err
}

// SetProjectRole byter en medlems roll mellan läsa och skriva. Bara
// för ägaren.
func (c *Core) SetProjectRole(actorID, projectID, accountID int64, role ProjectRole) error {
	err := c.inTx(func(tx *sql.Tx) error {
		if _, _, err := c.owner(tx, actorID, projectID); err != nil {
			return err
		}
		if !validMemberRole(role) {
			return ErrNotFound
		}
		if accountID == actorID {
			return ErrOwnerMustRemain
		}
		res, err := tx.Exec(`UPDATE project_members SET role = ? WHERE project_id = ? AND account_id = ?`, role, projectID, accountID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err == nil {
		c.opts.Notifier.ChannelsChanged()
	}
	return err
}

// RemoveProjectMember tar bort en medlem. Ägaren kan ta bort andra, och
// var och en kan lämna själv. Ägaren kan inte lämna.
func (c *Core) RemoveProjectMember(actorID, projectID, accountID int64) error {
	err := c.inTx(func(tx *sql.Tx) error {
		_, p, err := c.member(tx, actorID, projectID)
		if err != nil {
			return err
		}
		switch {
		case accountID == actorID && p.Role == ProjectOwner:
			return ErrOwnerMustRemain
		case accountID != actorID && p.Role != ProjectOwner:
			return ErrNotOwner
		}
		res, err := tx.Exec(`DELETE FROM project_members WHERE project_id = ? AND account_id = ?`, projectID, accountID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(`DELETE FROM project_markers WHERE project_id = ? AND account_id = ?`, projectID, accountID)
		return err
	})
	if err == nil {
		c.opts.Notifier.ChannelsChanged()
	}
	return err
}

// DeleteProject tar bort projektet med kod, kanal och historik. Det går
// inte att ångra. För ägaren, och för sysop som då inte behöver vara
// medlem. När sysop gör det loggas det.
func (c *Core) DeleteProject(actorID, projectID int64) error {
	var blobs []string
	err := c.inTx(func(tx *sql.Tx) error {
		actor, err := c.active(tx, actorID)
		if err != nil {
			return err
		}
		var name string
		if actor.IsSysop() {
			err = tx.QueryRow(`SELECT name FROM projects WHERE id = ?`, projectID).Scan(&name)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if err := c.audit(tx, &actorID, "project.delete", name, ""); err != nil {
				return err
			}
		} else if _, _, err := c.owner(tx, actorID, projectID); err != nil {
			return err
		}
		if blobs, err = c.dropProjectFiles(tx, projectID); err != nil {
			return err
		}
		for _, query := range []string{
			`DELETE FROM read_markers WHERE channel_id IN (SELECT id FROM channels WHERE project_id = ?)`,
			`DELETE FROM messages WHERE channel_id IN (SELECT id FROM channels WHERE project_id = ?)`,
			`DELETE FROM channels WHERE project_id = ?`,
			`DELETE FROM project_markers WHERE project_id = ?`,
			`DELETE FROM project_events WHERE project_id = ?`,
			`DELETE FROM project_runs WHERE project_id = ?`,
			`DELETE FROM project_members WHERE project_id = ?`,
			`DELETE FROM projects WHERE id = ?`,
		} {
			if _, err := tx.Exec(query, projectID); err != nil {
				return err
			}
		}
		// Sist, så att ett fel här rullar tillbaka allt ovan.
		return c.opts.Repos.Delete(projectID)
	})
	if err == nil {
		for _, blob := range blobs {
			c.opts.Blobs.Delete(blob)
		}
		c.opts.Notifier.ChannelsChanged()
	}
	return err
}

// ProjectSummary är det sysop får se om ett projekt: att det finns och
// vem som äger det, men ingenting av innehållet.
type ProjectSummary struct {
	ID      int64
	Name    string
	Owner   string
	Members int
}

// AllProjects listar alla projekt. Bara för sysop.
func (c *Core) AllProjects(actorID int64) ([]ProjectSummary, error) {
	if _, err := c.sysop(c.db, actorID); err != nil {
		return nil, err
	}
	rows, err := c.db.Query(`
		SELECT p.id, p.name,
		       COALESCE((SELECT a.name FROM project_members m JOIN accounts a ON a.id = m.account_id
		                 WHERE m.project_id = p.id AND m.role = 'owner'), ''),
		       (SELECT COUNT(*) FROM project_members m WHERE m.project_id = p.id)
		FROM projects p ORDER BY p.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []ProjectSummary
	for rows.Next() {
		var s ProjectSummary
		if err := rows.Scan(&s.ID, &s.Name, &s.Owner, &s.Members); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

const eventQuery = `
	SELECT e.id, e.project_id, p.name, e.account_id, a.name, e.kind, e.ref, e.commits, e.summary, e.created_at
	FROM project_events e JOIN projects p ON p.id = e.project_id JOIN accounts a ON a.id = e.account_id `

func scanEvents(rows *sql.Rows) ([]ProjectEvent, error) {
	defer rows.Close()
	var list []ProjectEvent
	for rows.Next() {
		var e ProjectEvent
		var at int64
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.Project, &e.AccountID, &e.Author, &e.Kind, &e.Ref, &e.Commits, &e.Summary, &at); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0)
		list = append(list, e)
	}
	return list, rows.Err()
}

// RecordPush antecknar att aktören har skickat commits till en gren, och
// säger till projektets medlemmar. Kräver skrivrätt.
func (c *Core) RecordPush(actorID, projectID int64, ref string, commits int, summary string) (ProjectEvent, error) {
	return c.recordEvent(actorID, projectID, "push", ref, commits, summary)
}

// RecordEdit antecknar att aktören har sparat en ändring från editorn.
// Kräver skrivrätt.
func (c *Core) RecordEdit(actorID, projectID int64, ref, summary string) (ProjectEvent, error) {
	return c.recordEvent(actorID, projectID, "edit", ref, 1, summary)
}

// ProjectWriter kontrollerar att aktören får ändra projektets kod.
func (c *Core) ProjectWriter(actorID, projectID int64) (Account, Project, error) {
	a, p, err := c.member(c.db, actorID, projectID)
	if err == nil && !p.Role.CanWrite() {
		err = ErrReadOnly
	}
	return a, p, err
}

func (c *Core) recordEvent(actorID, projectID int64, kind, ref string, commits int, summary string) (ProjectEvent, error) {
	var e ProjectEvent
	var audience []int64
	err := c.inTx(func(tx *sql.Tx) error {
		actor, p, err := c.member(tx, actorID, projectID)
		if err != nil {
			return err
		}
		if !p.Role.CanWrite() {
			return ErrReadOnly
		}
		now := c.unix()
		e = ProjectEvent{ProjectID: p.ID, Project: p.Name, AccountID: actorID, Author: actor.Name, Kind: kind,
			Ref: sanitize.Line(ref), Commits: commits, Summary: sanitize.Line(summary), At: time.Unix(now, 0)}
		res, err := tx.Exec(`INSERT INTO project_events (project_id, account_id, kind, ref, commits, summary, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			e.ProjectID, e.AccountID, e.Kind, e.Ref, e.Commits, e.Summary, now)
		if err != nil {
			return err
		}
		e.ID, _ = res.LastInsertId()
		audience, err = c.projectAudience(tx, projectID)
		return err
	})
	if err == nil {
		c.opts.Notifier.ProjectEvent(e, audience)
	}
	return e, err
}

// ProjectEvents ger det senaste som hänt i projektet, nyast först.
func (c *Core) ProjectEvents(actorID, projectID int64, limit int) ([]ProjectEvent, error) {
	if _, _, err := c.member(c.db, actorID, projectID); err != nil {
		return nil, err
	}
	rows, err := c.db.Query(eventQuery+`WHERE e.project_id = ? ORDER BY e.id DESC LIMIT ?`, projectID, limit)
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

// MarkProjectSeen antecknar att aktören har sett projektets händelser
// fram till och med eventID. Märket flyttas aldrig bakåt.
func (c *Core) MarkProjectSeen(actorID, projectID, eventID int64) error {
	if _, _, err := c.member(c.db, actorID, projectID); err != nil {
		return err
	}
	_, err := c.db.Exec(`
		INSERT INTO project_markers (account_id, project_id, last_event_id) VALUES (?, ?, ?)
		ON CONFLICT (account_id, project_id)
		DO UPDATE SET last_event_id = MAX(last_event_id, excluded.last_event_id)`, actorID, projectID, eventID)
	return err
}

// ProjectNews är "Sedan sist" för ett projekt.
type ProjectNews struct {
	Project Project
	Unseen  int
	Latest  []ProjectEvent // de senaste osedda, äldst först
}

// ProjectsSinceLast ger, för varje projekt med något nytt, vad andra har
// gjort sedan aktören senast tittade. Är projekt inte påslaget för
// aktören är svaret tomt.
func (c *Core) ProjectsSinceLast(actorID int64, latest int) ([]ProjectNews, error) {
	projects, err := c.Projects(actorID)
	if errors.Is(err, ErrFeatureOff) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var news []ProjectNews
	for _, p := range projects {
		const unseen = `e.project_id = ?1 AND e.account_id <> ?2 AND e.id > COALESCE(
			(SELECT last_event_id FROM project_markers WHERE account_id = ?2 AND project_id = ?1), 0)`
		n := ProjectNews{Project: p}
		if err := c.db.QueryRow(`SELECT COUNT(*) FROM project_events e WHERE `+unseen, p.ID, actorID).Scan(&n.Unseen); err != nil {
			return nil, err
		}
		if n.Unseen == 0 {
			continue
		}
		rows, err := c.db.Query(eventQuery+`WHERE `+unseen+` ORDER BY e.id DESC LIMIT ?3`, p.ID, actorID, latest)
		if err != nil {
			return nil, err
		}
		if n.Latest, err = scanEvents(rows); err != nil {
			return nil, err
		}
		for i, j := 0, len(n.Latest)-1; i < j; i, j = i+1, j-1 {
			n.Latest[i], n.Latest[j] = n.Latest[j], n.Latest[i]
		}
		news = append(news, n)
	}
	return news, nil
}

// GitAccess avgör vad kontot får göra med projektets arkiv över Git.
// Den som inte är medlem får ErrNotFound, och den som vill skicka kod
// utan skrivrätt får ErrReadOnly.
func (c *Core) GitAccess(actorID int64, projectName string, write bool) (Project, error) {
	p, err := c.ProjectByName(actorID, projectName)
	if err != nil {
		return p, err
	}
	if write && !p.Role.CanWrite() {
		return p, ErrReadOnly
	}
	return p, nil
}
