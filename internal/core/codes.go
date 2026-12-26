package core

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// CodeLifetime är hur länge en kod gäller.
const CodeLifetime = 7 * 24 * time.Hour

// Koder består av 20 tecken ur ett alfabet utan förväxlingsbara tecken
// (inget I, L, O eller U), alltså 100 bitar slump. Därför räcker en
// vanlig SHA-256 som hash: det finns inget att gissa sig till.
const codeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func newCode() string {
	raw := make([]byte, 20)
	rand.Read(raw) // ger aldrig fel
	var b strings.Builder
	for i, x := range raw {
		if i > 0 && i%5 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(codeAlphabet[x%32])
	}
	return b.String()
}

// hashCode förlåter gemener, mellanslag, bindestreck och de vanligaste
// felläsningarna (O som 0, I och L som 1) innan koden hashas.
func hashCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		switch r {
		case ' ', '-':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		b.WriteRune(r)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// CreateInvite skapar en inbjudningskod. Bara för sysop. Koden visas en
// gång och går inte att få fram igen, bara dess hash sparas.
func (c *Core) CreateInvite(actorID int64) (string, error) {
	var code string
	err := c.inTx(func(tx *sql.Tx) error {
		if _, err := c.sysop(tx, actorID); err != nil {
			return err
		}
		var err error
		code, err = c.createCode(tx, &actorID, nil)
		if err != nil {
			return err
		}
		return c.audit(tx, &actorID, "invite.create", "", "")
	})
	return code, err
}

// CreateInviteFromServer är samma sak för kommandot på servern.
func (c *Core) CreateInviteFromServer() (string, error) {
	var code string
	err := c.inTx(func(tx *sql.Tx) error {
		var err error
		code, err = c.createCode(tx, nil, nil)
		if err != nil {
			return err
		}
		return c.audit(tx, nil, "invite.create", "", "från serverkommando")
	})
	return code, err
}

// CreateKeyCode skapar en kod som lägger en ny nyckel på aktörens eget
// konto. Man anger den på kodskärmen från den nya enheten.
func (c *Core) CreateKeyCode(actorID int64) (string, error) {
	var code string
	err := c.inTx(func(tx *sql.Tx) error {
		if _, err := c.active(tx, actorID); err != nil {
			return err
		}
		var err error
		code, err = c.createCode(tx, &actorID, &actorID)
		if err != nil {
			return err
		}
		return c.audit(tx, &actorID, "keycode.create", "", "")
	})
	return code, err
}

func (c *Core) createCode(tx *sql.Tx, createdBy, forAccount *int64) (string, error) {
	code := newCode()
	now := c.now()
	_, err := tx.Exec(`INSERT INTO invite_codes (code_hash, created_by, for_account, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		hashCode(code), createdBy, forAccount, now.Unix(), now.Add(CodeLifetime).Unix())
	return code, err
}

// CodeKind säger vad en giltig kod är till för.
type CodeKind int

const (
	CodeInvite CodeKind = iota // ger ett nytt konto
	CodeKey                    // lägger en nyckel på ett befintligt konto
)

// validCode slår upp en oanvänd kod som inte gått ut.
func (c *Core) validCode(q querier, code string) (id int64, forAccount sql.NullInt64, err error) {
	err = q.QueryRow(`
		SELECT id, for_account FROM invite_codes
		WHERE code_hash = ? AND used_at IS NULL AND expires_at > ?`,
		hashCode(code), c.unix()).Scan(&id, &forAccount)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrBadCode
	}
	return id, forAccount, err
}

// CheckCode säger om koden gäller och vad den är till för, utan att
// förbruka den. Kodskärmen använder det för att veta om den ska fråga
// efter ett namn.
func (c *Core) CheckCode(code string) (CodeKind, error) {
	_, forAccount, err := c.validCode(c.db, code)
	if err != nil {
		return 0, err
	}
	if forAccount.Valid {
		return CodeKey, nil
	}
	return CodeInvite, nil
}

// Register förbrukar en inbjudningskod och skapar ett medlemskonto med
// den nyckel som anslutningen gjordes med.
func (c *Core) Register(code, name string, key ssh.PublicKey) (Account, error) {
	var a Account
	err := c.inTx(func(tx *sql.Tx) error {
		codeID, forAccount, err := c.validCode(tx, code)
		if err != nil {
			return err
		}
		if forAccount.Valid {
			return ErrBadCode // en nyckelkod kan inte ge ett nytt konto
		}
		a, err = c.createAccount(tx, name, RoleMember, key)
		if err != nil {
			return err
		}
		if err := c.useCode(tx, codeID, a.ID); err != nil {
			return err
		}
		return c.audit(tx, &a.ID, "account.register", a.Name, "")
	})
	return a, err
}

// AddKeyWithCode förbrukar en nyckelkod och lägger nyckeln på det konto
// som skapade koden.
func (c *Core) AddKeyWithCode(code string, key ssh.PublicKey) (Account, error) {
	var a Account
	err := c.inTx(func(tx *sql.Tx) error {
		codeID, forAccount, err := c.validCode(tx, code)
		if err != nil {
			return err
		}
		if !forAccount.Valid {
			return ErrBadCode
		}
		a, err = c.active(tx, forAccount.Int64)
		if err != nil {
			return err
		}
		if err := c.addKey(tx, a.ID, key, "tillagd "+c.now().Format("2006-01-02")); err != nil {
			return err
		}
		if err := c.useCode(tx, codeID, a.ID); err != nil {
			return err
		}
		return c.audit(tx, &a.ID, "key.add", Fingerprint(key), "")
	})
	return a, err
}

// useCode märker koden som använd. Villkoret used_at IS NULL gör att
// två samtidiga försök aldrig båda kan lyckas.
func (c *Core) useCode(tx *sql.Tx, codeID, usedBy int64) error {
	res, err := tx.Exec(`UPDATE invite_codes SET used_at = ?, used_by = ? WHERE id = ? AND used_at IS NULL`,
		c.unix(), usedBy, codeID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrBadCode
	}
	return nil
}

// OpenInvites räknar inbjudningskoder som fortfarande går att använda.
// Bara för sysop.
func (c *Core) OpenInvites(actorID int64) (int, error) {
	if _, err := c.sysop(c.db, actorID); err != nil {
		return 0, err
	}
	var n int
	err := c.db.QueryRow(`
		SELECT COUNT(*) FROM invite_codes
		WHERE used_at IS NULL AND for_account IS NULL AND expires_at > ?`, c.unix()).Scan(&n)
	return n, err
}
