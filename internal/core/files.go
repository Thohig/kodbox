package core

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"kodbox/internal/sanitize"
)

// Filarkivet: areor med filer som medlemmarna delar med varandra. De
// vanliga areorna skapas av sysop och syns för alla. Varje projekt har
// dessutom en egen area som bara medlemmarna ser.
//
// Här finns reglerna och det som står i databasen. Filernas innehåll
// ligger på disk och sköts av den som anropar: först skrivs innehållet,
// sedan antecknas filen här med AddFile.

// FileLimits är gränserna för filarkivet.
type FileLimits struct {
	Enabled    bool
	MaxFile    int64 // största fil, i byte
	PerAccount int64 // utrymme per konto
	Total      int64 // utrymme sammanlagt
	Approve    bool  // nya filer i de vanliga areorna väntar på sysop
}

// Blobs är lagringen av filernas innehåll. Core säger till när ett
// innehåll inte längre behövs.
type Blobs interface {
	Delete(blob string) error
}

type nopBlobs struct{}

func (nopBlobs) Delete(string) error { return nil }

const (
	fileNameMax        = 80
	fileDescriptionMax = 2000
	areaDescriptionMax = 80

	// ProjectAreas är mappen som projektens areor ligger under i
	// sökvägen för sftp. En vanlig area får inte heta så.
	ProjectAreas = "projekt"
)

var (
	ErrFilesOff     = errors.New("filarkivet är inte påslaget på den här servern")
	ErrBadAreaName  = errors.New("areans namn ska vara 2–32 tecken: a–z, siffror, - och _, och börja med en bokstav eller siffra")
	ErrBadFileName  = errors.New("filnamnet ska vara 1–80 tecken, utan snedstreck och utan punkt först")
	ErrFileExists   = errors.New("det finns redan en fil med det namnet i arean")
	ErrFileTooBig   = errors.New("filen är större än vad servern tar emot")
	ErrFileQuota    = errors.New("du har använt allt utrymme ditt konto har i filarkivet. Ta bort något först")
	ErrFilesFull    = errors.New("filarkivet är fullt. Säg till sysop")
	ErrAreaNotEmpty = errors.New("arean har filer i sig. Ta bort dem först")
	ErrEmptyFile    = errors.New("filen är tom")
)

type FileArea struct {
	ID          int64
	Name        string // projektets namn för ett projekts area
	Description string
	ProjectID   int64 // 0 = en vanlig area som alla ser
	Files       int   // filer aktören ser
	Bytes       int64

	// CanUpload och CanManage gäller den som frågar. Manage är att ta
	// bort och beskriva andras filer.
	CanUpload bool
	CanManage bool
}

// Path är areans sökväg för sftp.
func (a FileArea) Path() string {
	if a.ProjectID != 0 {
		return "/" + ProjectAreas + "/" + a.Name
	}
	return "/" + a.Name
}

type File struct {
	ID          int64
	AreaID      int64
	Area        string
	ProjectID   int64
	Name        string
	Blob        string
	Size        int64
	SHA256      string
	Description string
	AccountID   int64
	Uploader    string
	At          time.Time
	Approved    bool
	Downloads   int
}

// Path är filens sökväg för sftp.
func (f File) Path() string {
	return FileArea{Name: f.Area, ProjectID: f.ProjectID}.Path() + "/" + f.Name
}

// FormatSize skriver en storlek så som den visas: 512 B, 3,4 kB, 12 MB.
func FormatSize(n int64) string {
	const kb, mb, gb = 1 << 10, 1 << 20, 1 << 30
	one := func(v float64, unit string) string {
		if v >= 10 {
			return fmt.Sprintf("%.0f %s", v, unit)
		}
		return strings.Replace(fmt.Sprintf("%.1f %s", v, unit), ".", ",", 1)
	}
	switch {
	case n < kb:
		return fmt.Sprintf("%d B", n)
	case n < mb:
		return one(float64(n)/kb, "kB")
	case n < gb:
		return one(float64(n)/mb, "MB")
	}
	return one(float64(n)/gb, "GB")
}

// CleanAreaName kontrollerar namnet på en vanlig area. Det används i
// sökvägen för sftp, så det är lika snävt som ett projektnamn.
func CleanAreaName(name string) (string, error) {
	clean, err := CleanProjectName(name)
	if err != nil || clean == ProjectAreas {
		return "", ErrBadAreaName
	}
	return clean, nil
}

// CleanFileName kontrollerar ett filnamn. Styrtecken tas bort; namn som
// skulle kunna peka utanför arean eller gömma filen godkänns inte.
func CleanFileName(name string) (string, error) {
	clean := sanitize.Line(name)
	n := utf8.RuneCountInString(clean)
	// Namnet sparas NFC-normaliserat. En Mac skickar å, ä och ö som
	// bokstav plus prickar, och det ska inte räknas som ett annat namn.
	if clean != norm.NFC.String(strings.TrimSpace(name)) || n < 1 || n > fileNameMax ||
		strings.ContainsAny(clean, `/\`) || strings.HasPrefix(clean, ".") {
		return "", ErrBadFileName
	}
	return clean, nil
}

// FilesEnabled säger om filarkivet är påslaget på servern.
func (c *Core) FilesEnabled() bool { return c.opts.Files.Enabled }

// filesActor är som active men kräver att filarkivet är påslaget.
func (c *Core) filesActor(q querier, actorID int64) (Account, error) {
	a, err := c.active(q, actorID)
	if err == nil && !c.opts.Files.Enabled {
		err = ErrFilesOff
	}
	return a, err
}

// ensureProjectAreas skapar arean för de projekt aktören är med i och
// som inte har någon än.
func (c *Core) ensureProjectAreas(q querier, actorID int64) error {
	_, err := q.Exec(`
		INSERT INTO file_areas (project_id, created_at)
		SELECT m.project_id, ?2 FROM project_members m
		WHERE m.account_id = ?1 AND NOT EXISTS (SELECT 1 FROM file_areas a WHERE a.project_id = m.project_id)`,
		actorID, c.unix())
	return err
}

// areaQuery ger areorna aktören ser, med antal filer och storlek för de
// filer aktören ser. Parametrar: ?1 konto, ?2 om projekt är påslaget,
// ?3 om aktören är sysop.
const areaQuery = `
	SELECT a.id, COALESCE(p.name, a.name), a.description, COALESCE(a.project_id, 0), COALESCE(m.role, ''),
	       COUNT(f.id), COALESCE(SUM(f.size), 0)
	FROM file_areas a
	LEFT JOIN projects p ON p.id = a.project_id
	LEFT JOIN project_members m ON m.project_id = a.project_id AND m.account_id = ?1
	LEFT JOIN files f ON f.area_id = a.id AND ` + visibleFile + `
	WHERE (a.project_id IS NULL OR (?2 AND m.account_id IS NOT NULL)) `

// visibleFile är villkoret för filerna aktören ser i en area den ser:
// de godkända, de egna, och för sysop alla i de vanliga areorna.
const visibleFile = `(f.approved OR f.account_id = ?1 OR (?3 AND a.project_id IS NULL))`

func (c *Core) scanArea(row interface{ Scan(...any) error }, actor Account, upload bool) (FileArea, error) {
	var a FileArea
	var role ProjectRole
	err := row.Scan(&a.ID, &a.Name, &a.Description, &a.ProjectID, &role, &a.Files, &a.Bytes)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	if a.ProjectID != 0 {
		a.CanUpload, a.CanManage = upload && role.CanWrite(), role == ProjectOwner
	} else {
		a.CanUpload, a.CanManage = upload, actor.IsSysop()
	}
	return a, err
}

// areaAccess är det som behövs för varje fråga om areor: aktören, om
// projekt är påslaget för den och om den får ladda upp.
func (c *Core) areaAccess(q querier, actorID int64) (actor Account, projects, upload bool, err error) {
	if actor, err = c.filesActor(q, actorID); err != nil {
		return
	}
	if projects, err = c.enabled(q, actorID, FeatureProjects); err != nil {
		return
	}
	upload, err = c.enabled(q, actorID, FeatureUpload)
	return
}

// FileAreas listar areorna aktören ser: de vanliga först, sedan
// projektens.
func (c *Core) FileAreas(actorID int64) ([]FileArea, error) {
	actor, projects, upload, err := c.areaAccess(c.db, actorID)
	if err != nil {
		return nil, err
	}
	if projects {
		if err := c.ensureProjectAreas(c.db, actorID); err != nil {
			return nil, err
		}
	}
	rows, err := c.db.Query(areaQuery+`GROUP BY a.id ORDER BY a.project_id IS NOT NULL, COALESCE(p.name, a.name)`,
		actorID, projects, actor.IsSysop())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []FileArea
	for rows.Next() {
		a, err := c.scanArea(rows, actor, upload)
		if err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

// area hämtar en area som aktören får se. En area man inte får se finns
// inte.
func (c *Core) area(q querier, actorID, areaID int64) (Account, FileArea, error) {
	actor, projects, upload, err := c.areaAccess(q, actorID)
	if err != nil {
		return actor, FileArea{}, err
	}
	a, err := c.scanArea(q.QueryRow(areaQuery+`AND a.id = ?4 GROUP BY a.id`, actorID, projects, actor.IsSysop(), areaID), actor, upload)
	return actor, a, err
}

// FileArea hämtar en area som aktören får se.
func (c *Core) FileArea(actorID, areaID int64) (FileArea, error) {
	_, a, err := c.area(c.db, actorID, areaID)
	return a, err
}

// FileAreaByName slår upp en area på namnet i sökvägen för sftp:
// project säger om det är ett projekts area.
func (c *Core) FileAreaByName(actorID int64, name string, project bool) (FileArea, error) {
	areas, err := c.FileAreas(actorID)
	if err != nil {
		return FileArea{}, err
	}
	for _, a := range areas {
		if a.Name == name && (a.ProjectID != 0) == project {
			return a, nil
		}
	}
	return FileArea{}, ErrNotFound
}

// ProjectFileArea ger projektets area, för en medlem.
func (c *Core) ProjectFileArea(actorID, projectID int64) (FileArea, error) {
	if _, err := c.filesActor(c.db, actorID); err != nil {
		return FileArea{}, err
	}
	_, p, err := c.member(c.db, actorID, projectID)
	if err != nil {
		return FileArea{}, err
	}
	return c.FileAreaByName(actorID, p.Name, true)
}

// CreateFileArea skapar en vanlig area. Bara för sysop.
func (c *Core) CreateFileArea(actorID int64, name, description string) (FileArea, error) {
	var a FileArea
	description = sanitize.Line(description)
	if utf8.RuneCountInString(description) > areaDescriptionMax {
		return a, ErrTooLong
	}
	err := c.inTx(func(tx *sql.Tx) error {
		if _, err := c.sysop(tx, actorID); err != nil {
			return err
		}
		if !c.opts.Files.Enabled {
			return ErrFilesOff
		}
		name, err := CleanAreaName(name)
		if err != nil {
			return err
		}
		var taken bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM file_areas WHERE name = ? AND project_id IS NULL)`, name).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return ErrNameTaken
		}
		res, err := tx.Exec(`INSERT INTO file_areas (name, description, created_at) VALUES (?, ?, ?)`, name, description, c.unix())
		if err != nil {
			return err
		}
		a = FileArea{Name: name, Description: description, CanUpload: true, CanManage: true}
		a.ID, _ = res.LastInsertId()
		return c.audit(tx, &actorID, "filearea.create", name, "")
	})
	return a, err
}

// DeleteFileArea tar bort en tom vanlig area. Bara för sysop.
func (c *Core) DeleteFileArea(actorID, areaID int64) error {
	return c.inTx(func(tx *sql.Tx) error {
		if _, err := c.sysop(tx, actorID); err != nil {
			return err
		}
		var name string
		var files int
		err := tx.QueryRow(`SELECT a.name, (SELECT COUNT(*) FROM files WHERE area_id = a.id)
			FROM file_areas a WHERE a.id = ? AND a.project_id IS NULL`, areaID).Scan(&name, &files)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if files > 0 {
			return ErrAreaNotEmpty
		}
		if _, err := tx.Exec(`DELETE FROM file_areas WHERE id = ?`, areaID); err != nil {
			return err
		}
		return c.audit(tx, &actorID, "filearea.delete", name, "")
	})
}

// fileQuery ger filer i areor aktören ser. Samma parametrar som
// areaQuery.
const fileQuery = `
	SELECT f.id, f.area_id, COALESCE(p.name, a.name), COALESCE(a.project_id, 0), f.name, f.blob, f.size, f.sha256,
	       f.description, f.account_id, u.name, f.created_at, f.approved, f.downloads
	FROM files f
	JOIN file_areas a ON a.id = f.area_id
	JOIN accounts u ON u.id = f.account_id
	LEFT JOIN projects p ON p.id = a.project_id
	LEFT JOIN project_members m ON m.project_id = a.project_id AND m.account_id = ?1
	WHERE (a.project_id IS NULL OR (?2 AND m.account_id IS NOT NULL)) AND ` + visibleFile + ` `

func scanFile(row interface{ Scan(...any) error }) (File, error) {
	var f File
	var at int64
	err := row.Scan(&f.ID, &f.AreaID, &f.Area, &f.ProjectID, &f.Name, &f.Blob, &f.Size, &f.SHA256,
		&f.Description, &f.AccountID, &f.Uploader, &at, &f.Approved, &f.Downloads)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	f.At = time.Unix(at, 0)
	return f, err
}

func (c *Core) queryFiles(actorID int64, where string, args ...any) ([]File, error) {
	actor, projects, _, err := c.areaAccess(c.db, actorID)
	if err != nil {
		return nil, err
	}
	rows, err := c.db.Query(fileQuery+where, append([]any{actorID, projects, actor.IsSysop()}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []File
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, f)
	}
	return list, rows.Err()
}

// Files listar filerna i en area, nyast först.
func (c *Core) Files(actorID, areaID int64) ([]File, error) {
	if _, _, err := c.area(c.db, actorID, areaID); err != nil {
		return nil, err
	}
	return c.queryFiles(actorID, `AND f.area_id = ?4 ORDER BY f.id DESC`, areaID)
}

// File hämtar en fil som aktören får se.
func (c *Core) File(actorID, fileID int64) (File, error) {
	list, err := c.queryFiles(actorID, `AND f.id = ?4`, fileID)
	if err != nil {
		return File{}, err
	}
	if len(list) == 0 {
		return File{}, ErrNotFound
	}
	return list[0], nil
}

// FileByName hämtar en fil i en area på namnet.
func (c *Core) FileByName(actorID, areaID int64, name string) (File, error) {
	list, err := c.queryFiles(actorID, `AND f.area_id = ?4 AND f.name_key = ?5`, areaID, strings.ToLower(norm.NFC.String(name)))
	if err != nil {
		return File{}, err
	}
	if len(list) == 0 {
		return File{}, ErrNotFound
	}
	return list[0], nil
}

// SearchFiles söker på namn och beskrivning i alla areor aktören ser.
func (c *Core) SearchFiles(actorID int64, query string, limit int) ([]File, error) {
	query = sanitize.Line(query)
	if query == "" {
		return nil, nil
	}
	pattern := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query) + "%"
	return c.queryFiles(actorID, `AND (f.name LIKE ?4 ESCAPE '\' OR f.description LIKE ?4 ESCAPE '\') ORDER BY f.id DESC LIMIT ?5`, pattern, limit)
}

// NewFiles ger filerna som andra har laddat upp sedan aktören senast
// tittade, nyast först.
func (c *Core) NewFiles(actorID int64, limit int) ([]File, error) {
	return c.queryFiles(actorID, `AND f.approved AND f.account_id <> ?1
		AND f.id > COALESCE((SELECT last_file_id FROM file_markers WHERE account_id = ?1), 0)
		ORDER BY f.id DESC LIMIT ?4`, limit)
}

// MarkFilesSeen antecknar att aktören har sett filerna fram till och
// med fileID. Märket flyttas aldrig bakåt.
func (c *Core) MarkFilesSeen(actorID, fileID int64) error {
	if _, err := c.filesActor(c.db, actorID); err != nil {
		return err
	}
	_, err := c.db.Exec(`
		INSERT INTO file_markers (account_id, last_file_id) VALUES (?, ?)
		ON CONFLICT (account_id) DO UPDATE SET last_file_id = MAX(last_file_id, excluded.last_file_id)`, actorID, fileID)
	return err
}

// spot är en plats för en fil i en area, som aktören får lägga den på.
type spot struct {
	actor Account
	area  FileArea
	name  string
	old   File // filen som ligger där och ska ersättas; ID 0 = platsen är ledig
}

// spot kontrollerar att aktören får lägga en fil med det namnet i arean.
// Ligger det redan en fil där går det bara med replace, och bara om
// aktören får ändra den filen.
func (c *Core) spot(q querier, actorID, areaID int64, name string, replace bool) (spot, error) {
	var s spot
	var err error
	if s.actor, s.area, err = c.area(q, actorID, areaID); err != nil {
		return s, err
	}
	if !s.area.CanUpload {
		if on, _ := c.enabled(q, actorID, FeatureUpload); !on {
			return s, ErrFeatureOff
		}
		return s, ErrReadOnly
	}
	if s.name, err = CleanFileName(name); err != nil {
		return s, err
	}
	var id int64
	err = q.QueryRow(`SELECT id FROM files WHERE area_id = ? AND name_key = ?`, areaID, strings.ToLower(s.name)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if !replace {
		return s, ErrFileExists
	}
	// En fil som aktören inte får ändra, eller inte ens ser för att den
	// väntar på sysop, tar bara upp namnet.
	_, s.old, err = c.manageFile(q, actorID, id)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrNotOwner) || errors.Is(err, ErrForbidden) {
		err = ErrFileExists
	}
	return s, err
}

// approved säger om en fil som aktören lägger på platsen syns genast,
// eller väntar på sysop.
func (c *Core) approved(s spot) bool {
	return !c.opts.Files.Approve || s.area.ProjectID != 0 || s.actor.IsSysop()
}

// room är hur stor en fil på platsen får vara som mest. Utrymmet som den
// gamla filen tar räknas som ledigt.
func (c *Core) room(q querier, s spot) (int64, error) {
	var mine, all int64
	if err := q.QueryRow(`SELECT COALESCE(SUM(size) FILTER (WHERE account_id = ?1), 0), COALESCE(SUM(size), 0) FROM files WHERE id <> ?2`,
		s.actor.ID, s.old.ID).Scan(&mine, &all); err != nil {
		return 0, err
	}
	l := c.opts.Files
	switch {
	case mine >= l.PerAccount:
		return 0, ErrFileQuota
	case all >= l.Total:
		return 0, ErrFilesFull
	}
	return min(l.MaxFile, l.PerAccount-mine, l.Total-all), nil
}

// UploadRoom säger hur stor en fil med det namnet får vara som mest när
// aktören lägger den i arean, eller varför det inte går. Anropas innan
// innehållet tas emot. Med replace får den ersätta en fil som aktören
// får ändra.
func (c *Core) UploadRoom(actorID, areaID int64, name string, replace bool) (int64, error) {
	s, err := c.spot(c.db, actorID, areaID, name, replace)
	if err != nil {
		return 0, err
	}
	return c.room(c.db, s)
}

// uploadError förklarar varför en fil av den storleken inte får plats,
// när den får vara högst room.
func (c *Core) uploadError(size, room int64) error {
	switch l := c.opts.Files; {
	case size <= room:
		return nil
	case size > l.MaxFile:
		return ErrFileTooBig
	case room == l.MaxFile:
		return ErrFileTooBig
	}
	return ErrFileQuota
}

// AddFile antecknar en fil vars innehåll redan ligger på disk som blob.
// Reglerna kontrolleras en gång till, nu med den verkliga storleken.
// Blir svaret ett fel ska den som anropar ta bort innehållet.
//
// En fil i en vanlig area väntar på sysop om servern är inställd så.
// Annars berättas det i kanalen: projektets för ett projekts area, den
// första vanliga kanalen för de andra.
//
// Med replace får filen ersätta en som aktören får ändra. Då behåller den
// sin beskrivning och sina hämtningar, och det berättas inte i kanalen:
// den som arbetar i en fil sparar ofta.
func (c *Core) AddFile(actorID, areaID int64, name, blob string, size int64, sha256 string, replace bool) (File, error) {
	var f File
	var m Message
	var audience []int64
	var old File
	err := c.inTx(func(tx *sql.Tx) error {
		s, err := c.spot(tx, actorID, areaID, name, replace)
		if err != nil {
			return err
		}
		old = s.old
		room, err := c.room(tx, s)
		if err != nil {
			return err
		}
		if size <= 0 {
			return ErrEmptyFile
		}
		if err := c.uploadError(size, room); err != nil {
			return err
		}
		now := c.unix()
		f = File{AreaID: s.area.ID, Area: s.area.Name, ProjectID: s.area.ProjectID, Name: s.name, Blob: blob, Size: size, SHA256: sha256,
			AccountID: actorID, Uploader: s.actor.Name, At: time.Unix(now, 0), Approved: c.approved(s)}
		if old.ID != 0 {
			f, err = c.replaceFile(tx, actorID, old, f)
			return err
		}
		res, err := tx.Exec(`INSERT INTO files (area_id, name, name_key, blob, size, sha256, account_id, approved, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, f.AreaID, f.Name, strings.ToLower(f.Name), f.Blob, f.Size, f.SHA256, actorID, f.Approved, now)
		if err != nil {
			return err
		}
		f.ID, _ = res.LastInsertId()
		if f.Approved && !unfinished(f.Name) {
			m, audience, err = c.announceFile(tx, f)
		}
		return err
	})
	if err != nil {
		return f, err
	}
	if m.ID != 0 {
		c.opts.Notifier.MessagePosted(m, audience)
	}
	if old.ID != 0 {
		c.opts.Blobs.Delete(old.Blob)
	}
	return f, nil
}

// unfinished säger om namnet är ett som sftp-klienter använder medan en
// fil är på väg upp. Den får sitt riktiga namn när den är framme, och
// först då är den något att berätta om.
func unfinished(name string) bool {
	name = strings.ToLower(name)
	return strings.HasSuffix(name, ".partial") || strings.HasSuffix(name, ".filepart") || strings.HasSuffix(name, ".part")
}

// replaceFile låter raden för old få innehållet, namnet och uppladdaren
// från f. Den som anropar tar bort old:s innehåll från disk efteråt.
func (c *Core) replaceFile(tx *sql.Tx, actorID int64, old, f File) (File, error) {
	if _, err := tx.Exec(`UPDATE files SET name = ?, name_key = ?, blob = ?, size = ?, sha256 = ?, account_id = ?, approved = ?, created_at = ? WHERE id = ?`,
		f.Name, strings.ToLower(f.Name), f.Blob, f.Size, f.SHA256, f.AccountID, f.Approved, f.At.Unix(), old.ID); err != nil {
		return f, err
	}
	f.ID, f.Description, f.Downloads = old.ID, old.Description, old.Downloads
	if old.AccountID != actorID && old.ProjectID == 0 {
		return f, c.audit(tx, &actorID, "file.replace", old.Uploader, old.Path())
	}
	return f, nil
}

// RenameFile byter namn på en fil inom arean. För den som laddade upp
// den och för den som sköter arean, om de också får ladda upp. Med
// replace får den ta platsen för en annan fil som aktören får ändra.
//
// I en area där filer väntar på sysop får filen vänta igen: namnet är en
// del av det som godkändes.
func (c *Core) RenameFile(actorID, fileID int64, name string, replace bool) (File, error) {
	var f, old File
	var m Message
	var audience []int64
	err := c.inTx(func(tx *sql.Tx) error {
		var err error
		if _, f, err = c.manageFile(tx, actorID, fileID); err != nil {
			return err
		}
		// Bara stora och små bokstäver skiljer: då är platsen filens egen.
		clean, err := CleanFileName(name)
		if err != nil {
			return err
		}
		same := strings.ToLower(clean) == strings.ToLower(f.Name)
		s, err := c.spot(tx, actorID, f.AreaID, name, replace || same)
		if err != nil {
			return err
		}
		if s.name == f.Name {
			return nil
		}
		before := f
		f.Name = s.name
		if f.Approved && !same {
			f.Approved = c.approved(s)
		}
		if s.old.ID != 0 && !same {
			old = s.old
			if _, err := tx.Exec(`DELETE FROM files WHERE id = ?`, f.ID); err != nil {
				return err
			}
			if f, err = c.replaceFile(tx, actorID, old, f); err != nil {
				return err
			}
		} else if _, err := tx.Exec(`UPDATE files SET name = ?, name_key = ?, approved = ? WHERE id = ?`, f.Name, strings.ToLower(f.Name), f.Approved, f.ID); err != nil {
			return err
		}
		if before.AccountID != actorID && before.ProjectID == 0 {
			if err := c.audit(tx, &actorID, "file.rename", before.Uploader, before.Path()+" → "+f.Name); err != nil {
				return err
			}
		}
		if old.ID == 0 && f.Approved && unfinished(before.Name) && !unfinished(f.Name) {
			m, audience, err = c.announceFile(tx, f)
		}
		return err
	})
	if err != nil {
		return f, err
	}
	if m.ID != 0 {
		c.opts.Notifier.MessagePosted(m, audience)
	}
	if old.ID != 0 {
		c.opts.Blobs.Delete(old.Blob)
	}
	return f, nil
}

// announceFile lägger en rad i kanalen om att filen finns.
func (c *Core) announceFile(tx *sql.Tx, f File) (Message, []int64, error) {
	var channelID int64
	var audience []int64
	var err error
	if f.ProjectID != 0 {
		err = tx.QueryRow(`SELECT id FROM channels WHERE project_id = ?`, f.ProjectID).Scan(&channelID)
		if err == nil {
			audience, err = c.projectAudience(tx, f.ProjectID)
		}
	} else {
		err = tx.QueryRow(`SELECT id FROM channels WHERE project_id IS NULL ORDER BY id LIMIT 1`).Scan(&channelID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, nil, nil // det finns ingen kanal att berätta i
	}
	if err != nil {
		return Message{}, nil, err
	}
	body := fmt.Sprintf("⬆ laddade upp %s (%s) i filarkivet, %s", f.Name, FormatSize(f.Size), strings.TrimPrefix(f.Path(), "/"))
	body = strings.TrimSuffix(body, "/"+f.Name)
	now := c.unix()
	res, err := tx.Exec(`INSERT INTO messages (channel_id, account_id, body, created_at) VALUES (?, ?, ?, ?)`, channelID, f.AccountID, body, now)
	if err != nil {
		return Message{}, nil, err
	}
	id, _ := res.LastInsertId()
	return Message{ID: id, ChannelID: channelID, AccountID: f.AccountID, Author: f.Uploader, Body: body, At: time.Unix(now, 0)}, audience, nil
}

// manageFile hämtar en fil som aktören får ändra: sin egen, eller en i
// en area aktören sköter.
func (c *Core) manageFile(tx querier, actorID, fileID int64) (Account, File, error) {
	actor, projects, _, err := c.areaAccess(tx, actorID)
	if err != nil {
		return actor, File{}, err
	}
	f, err := scanFile(tx.QueryRow(fileQuery+`AND f.id = ?4`, actorID, projects, actor.IsSysop(), fileID))
	if err != nil {
		return actor, f, err
	}
	if f.AccountID == actorID {
		return actor, f, nil
	}
	_, a, err := c.area(tx, actorID, f.AreaID)
	if err == nil && !a.CanManage {
		if a.ProjectID != 0 {
			err = ErrNotOwner
		} else {
			err = ErrForbidden
		}
	}
	return actor, f, err
}

// SetFileDescription sätter filens beskrivning. För den som laddade upp
// filen och för den som sköter arean.
func (c *Core) SetFileDescription(actorID, fileID int64, text string) error {
	text = strings.TrimSpace(sanitize.Code(text))
	if utf8.RuneCountInString(text) > fileDescriptionMax {
		return ErrTooLong
	}
	return c.inTx(func(tx *sql.Tx) error {
		if _, _, err := c.manageFile(tx, actorID, fileID); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE files SET description = ? WHERE id = ?`, text, fileID)
		return err
	})
}

// ApproveFile släpper fram en fil som väntar, och berättar det i
// kanalen. Bara för sysop.
func (c *Core) ApproveFile(actorID, fileID int64) error {
	var m Message
	var audience []int64
	err := c.inTx(func(tx *sql.Tx) error {
		if _, err := c.sysop(tx, actorID); err != nil {
			return err
		}
		_, f, err := c.manageFile(tx, actorID, fileID)
		if err != nil {
			return err
		}
		if f.Approved {
			return nil
		}
		if _, err := tx.Exec(`UPDATE files SET approved = 1 WHERE id = ?`, fileID); err != nil {
			return err
		}
		if err := c.audit(tx, &actorID, "file.approve", f.Uploader, f.Path()); err != nil {
			return err
		}
		m, audience, err = c.announceFile(tx, f)
		return err
	})
	if err == nil && m.ID != 0 {
		c.opts.Notifier.MessagePosted(m, audience)
	}
	return err
}

// DeleteFile tar bort en fil med innehåll. För den som laddade upp den
// och för den som sköter arean. När någon annan än uppladdaren gör det
// i en vanlig area loggas det.
func (c *Core) DeleteFile(actorID, fileID int64) error {
	var f File
	err := c.inTx(func(tx *sql.Tx) error {
		var err error
		if _, f, err = c.manageFile(tx, actorID, fileID); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM files WHERE id = ?`, fileID); err != nil {
			return err
		}
		if f.AccountID != actorID && f.ProjectID == 0 {
			return c.audit(tx, &actorID, "file.delete", f.Uploader, f.Path())
		}
		return nil
	})
	if err == nil {
		// Raden är borta. Går innehållet inte att ta bort blir det
		// liggande på disk, men ingen kommer åt det.
		c.opts.Blobs.Delete(f.Blob)
	}
	return err
}

// FetchFile hämtar en fil för nedladdning och räknar hämtningen.
func (c *Core) FetchFile(actorID, fileID int64) (File, error) {
	f, err := c.File(actorID, fileID)
	if err != nil {
		return f, err
	}
	if _, err := c.db.Exec(`UPDATE files SET downloads = downloads + 1 WHERE id = ?`, fileID); err != nil {
		return f, err
	}
	f.Downloads++
	return f, nil
}

// FileUsage säger hur mycket utrymme aktören använder i filarkivet och
// hur mycket ett konto får använda.
func (c *Core) FileUsage(actorID int64) (used, allowed int64, err error) {
	if _, err = c.filesActor(c.db, actorID); err != nil {
		return
	}
	err = c.db.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM files WHERE account_id = ?`, actorID).Scan(&used)
	return used, c.opts.Files.PerAccount, err
}

// dropProjectFiles tar bort projektets area och filer ur databasen och
// ger namnen på innehållet som ska tas bort från disk.
func (c *Core) dropProjectFiles(tx *sql.Tx, projectID int64) ([]string, error) {
	rows, err := tx.Query(`SELECT f.blob FROM files f JOIN file_areas a ON a.id = f.area_id WHERE a.project_id = ?`, projectID)
	if err != nil {
		return nil, err
	}
	var blobs []string
	for rows.Next() {
		var blob string
		if err := rows.Scan(&blob); err != nil {
			rows.Close()
			return nil, err
		}
		blobs = append(blobs, blob)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, query := range []string{
		`DELETE FROM files WHERE area_id IN (SELECT id FROM file_areas WHERE project_id = ?)`,
		`DELETE FROM file_areas WHERE project_id = ?`,
	} {
		if _, err := tx.Exec(query, projectID); err != nil {
			return nil, err
		}
	}
	return blobs, nil
}

// AddFileFromServer lägger en fil i en vanlig area, och skapar arean om
// den saknas. Den är till för kommandon som körs på servern: filen
// väntar inte på godkännande och det berättas inte i kanalen. Finns
// redan en fil med det namnet görs inget, och svaret är falskt. Blir
// svaret falskt eller ett fel ska den som anropar ta bort innehållet.
func (c *Core) AddFileFromServer(accountID int64, area, areaDescription, name, description, blob string, size int64, sha256 string) (bool, error) {
	added := false
	err := c.inTx(func(tx *sql.Tx) error {
		if !c.opts.Files.Enabled {
			return ErrFilesOff
		}
		if _, err := c.active(tx, accountID); err != nil {
			return err
		}
		area, err := CleanAreaName(area)
		if err != nil {
			return err
		}
		if name, err = CleanFileName(name); err != nil {
			return err
		}
		now := c.unix()
		var areaID int64
		err = tx.QueryRow(`SELECT id FROM file_areas WHERE name = ? AND project_id IS NULL`, area).Scan(&areaID)
		if errors.Is(err, sql.ErrNoRows) {
			var res sql.Result
			if res, err = tx.Exec(`INSERT INTO file_areas (name, description, created_at) VALUES (?, ?, ?)`, area, sanitize.Line(areaDescription), now); err == nil {
				areaID, _ = res.LastInsertId()
			}
		}
		if err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO files (area_id, name, name_key, blob, size, sha256, description, account_id, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (area_id, name_key) DO NOTHING`,
			areaID, name, strings.ToLower(name), blob, size, sha256, strings.TrimSpace(sanitize.Code(description)), accountID, now)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		added = n > 0
		return nil
	})
	return added, err
}
