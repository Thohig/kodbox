// Package core innehåller Kodbox regler: konton, nycklar, koder, roller,
// chatt och logg. Allt som gränssnittet gör går genom det här paketet,
// och varje åtgärd kontrollerar själv att den som ber om den får göra den.
// Behörigheten läses från databasen vid varje anrop, så ett avstängt konto
// eller en ändrad roll slår igenom direkt även i pågående sessioner.
package core

import (
	"database/sql"
	"errors"
	"math/rand/v2"
	"time"

	"kodbox/internal/limits"
)

type Role string

const (
	RoleSysop  Role = "sysop"
	RoleMember Role = "member"
)

type Account struct {
	ID        int64
	Name      string
	Role      Role
	Disabled  bool
	CreatedAt time.Time

	// HideTyping: andra ser inte vad kontot skriver i chatten förrän
	// raden är skickad.
	HideTyping bool

	// Chime: terminalen ger en signal när någon annan ringer upp.
	Chime bool
}

func (a Account) IsSysop() bool { return a.Role == RoleSysop }

// Felen är skrivna så att de kan visas direkt för användaren.
var (
	ErrForbidden    = errors.New("det där får bara sysop göra")
	ErrDisabled     = errors.New("kontot är avstängt")
	ErrNotFound     = errors.New("finns inte")
	ErrUnknownKey   = errors.New("okänd nyckel")
	ErrBadCode      = errors.New("koden är ogiltig, använd eller för gammal")
	ErrBadName      = errors.New("namnet ska vara 2–16 tecken: bokstäver, siffror, - och _")
	ErrNameTaken    = errors.New("namnet är upptaget")
	ErrKeyInUse     = errors.New("nyckeln hör redan till ett konto")
	ErrLastKey      = errors.New("kontots sista nyckel kan inte tas bort")
	ErrSelf         = errors.New("du kan inte stänga av dig själv")
	ErrEmptyMessage = errors.New("tomt meddelande")
	ErrTooLong      = errors.New("meddelandet är för långt")
	ErrTooFast      = errors.New("du skriver för fort, vänta en liten stund")
)

// Notifier får veta när något hänt som pågående sessioner ska märka.
// Hubben implementerar det. Anropen får inte blockera.
//
// audience är kontona som ska få veta. nil betyder alla som är inne; en
// tom lista betyder ingen.
type Notifier interface {
	MessagePosted(m Message, audience []int64)
	MessageDeleted(m Message, audience []int64)
	MessageChanged(m Message, audience []int64) // en omröstning har fått en röst eller avslutats
	ProjectEvent(e ProjectEvent, audience []int64)
	ChannelsChanged()               // kanaler, projekt eller medlemskap har ändrats
	AccountChanged(accountID int64) // kontots funktioner har ändrats
	AccountDisabled(accountID int64)
	KeyRemoved(fingerprint string)
	BoardChanged() // något på anslagstavlan har ändrats
}

type Options struct {
	Notifier      Notifier     // nil = ingen får veta något
	ChatRate      *limits.Rate // nil = ingen gräns
	ChatMaxLength int          // 0 = 500 tecken

	Repos              Repos // nil = inga arkiv skapas (tester)
	ProjectsPerAccount int   // 0 = 10
	MembersPerProject  int   // 0 = 20

	Vault Vault // nil = inga hemligheter kan lagras

	GitHub     bool // GitHub-kopplingen är påslagen på servern
	Mail       bool // e-postklienten är påslagen på servern
	Containers bool // servern kör projektens kod i containrar
	Tower      bool // spelet Ormtornet är påslaget på servern

	Files FileLimits // filarkivet; avstängt om inte Enabled är satt
	Blobs Blobs      // nil = inget innehåll tas bort från disk (tester)
}

type Core struct {
	db   *sql.DB
	opts Options
	now  func() time.Time

	random func(n int) int // ett tal från 0 till n-1, för tärning och slant
}

func New(db *sql.DB, opts Options) *Core {
	if opts.Notifier == nil {
		opts.Notifier = nopNotifier{}
	}
	if opts.ChatMaxLength == 0 {
		opts.ChatMaxLength = 500
	}
	if opts.Repos == nil {
		opts.Repos = nopRepos{}
	}
	if opts.ProjectsPerAccount == 0 {
		opts.ProjectsPerAccount = 10
	}
	if opts.Blobs == nil {
		opts.Blobs = nopBlobs{}
	}
	if opts.MembersPerProject == 0 {
		opts.MembersPerProject = 20
	}
	return &Core{db: db, opts: opts, now: time.Now, random: rand.IntN}
}

type nopNotifier struct{}

func (nopNotifier) MessagePosted(Message, []int64)     {}
func (nopNotifier) MessageDeleted(Message, []int64)    {}
func (nopNotifier) MessageChanged(Message, []int64)    {}
func (nopNotifier) ProjectEvent(ProjectEvent, []int64) {}
func (nopNotifier) ChannelsChanged()                   {}
func (nopNotifier) AccountChanged(int64)               {}
func (nopNotifier) AccountDisabled(int64)              {}
func (nopNotifier) KeyRemoved(string)                  {}
func (nopNotifier) BoardChanged()                      {}

// querier är det som *sql.DB och *sql.Tx har gemensamt.
type querier interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// inTx kör fn i en transaktion som rullas tillbaka om fn ger fel.
func (c *Core) inTx(fn func(tx *sql.Tx) error) error {
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (c *Core) unix() int64 { return c.now().Unix() }

const accountColumns = `id, name, role, disabled_at IS NOT NULL, created_at, hide_typing, chime`

func scanAccount(row interface{ Scan(...any) error }) (Account, error) {
	var a Account
	var created int64
	err := row.Scan(&a.ID, &a.Name, &a.Role, &a.Disabled, &created, &a.HideTyping, &a.Chime)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.CreatedAt = time.Unix(created, 0)
	return a, err
}

// active hämtar aktören och kräver att kontot inte är avstängt.
// Alla åtgärder börjar här eller i sysop.
func (c *Core) active(q querier, actorID int64) (Account, error) {
	a, err := scanAccount(q.QueryRow(`SELECT `+accountColumns+` FROM accounts WHERE id = ?`, actorID))
	if err != nil {
		return a, err
	}
	if a.Disabled {
		return a, ErrDisabled
	}
	return a, nil
}

// sysop är som active men kräver dessutom rollen sysop.
func (c *Core) sysop(q querier, actorID int64) (Account, error) {
	a, err := c.active(q, actorID)
	if err != nil {
		return a, err
	}
	if !a.IsSysop() {
		return a, ErrForbidden
	}
	return a, nil
}

// Account hämtar ett konto. Används av sessionen för att läsa om sin
// egen roll och status.
func (c *Core) Account(id int64) (Account, error) {
	return scanAccount(c.db.QueryRow(`SELECT `+accountColumns+` FROM accounts WHERE id = ?`, id))
}
