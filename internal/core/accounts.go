package core

import (
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
	"golang.org/x/text/unicode/norm"

	"kodbox/internal/sanitize"
)

// CleanName kontrollerar ett namn och ger tillbaka det i normaliserad form
// tillsammans med nyckeln som avgör om två namn är samma ("Åsa" = "åsa").
// Bara latinska bokstäver (å ä ö ingår), siffror, - och _ är tillåtna,
// så ett namn kan aldrig innehålla styrkoder eller förväxlingsbara alfabet.
func CleanName(name string) (clean, key string, err error) {
	clean = norm.NFC.String(strings.TrimSpace(name))
	if n := utf8.RuneCountInString(clean); n < 2 || n > 16 {
		return "", "", ErrBadName
	}
	for _, r := range clean {
		letter := unicode.Is(unicode.Latin, r) && unicode.IsLetter(r)
		if !letter && !(r >= '0' && r <= '9') && r != '-' && r != '_' {
			return "", "", ErrBadName
		}
	}
	return clean, strings.ToLower(clean), nil
}

// Fingerprint är nyckelns SHA256-fingeravtryck, samma som ssh-keygen -l visar.
func Fingerprint(key ssh.PublicKey) string { return ssh.FingerprintSHA256(key) }

// Login slår upp kontot som nyckeln hör till. SSH-användarnamnet spelar
// ingen roll. ErrUnknownKey betyder att nyckeln inte hör till något konto.
func (c *Core) Login(key ssh.PublicKey) (Account, error) {
	fp := Fingerprint(key)
	a, err := scanAccount(c.db.QueryRow(`
		SELECT a.id, a.name, a.role, a.disabled_at IS NOT NULL, a.created_at, a.hide_typing, a.chime
		FROM ssh_keys k JOIN accounts a ON a.id = k.account_id
		WHERE k.fingerprint = ?`, fp))
	if errors.Is(err, ErrNotFound) {
		return a, ErrUnknownKey
	}
	if err != nil {
		return a, err
	}
	if a.Disabled {
		return a, ErrDisabled
	}
	_, err = c.db.Exec(`UPDATE ssh_keys SET last_used_at = ? WHERE fingerprint = ?`, c.unix(), fp)
	return a, err
}

// CreateSysop skapar ett sysop-konto direkt, utan kod. Anropas bara från
// kommandot på servern, aldrig från en session.
func (c *Core) CreateSysop(name string, key ssh.PublicKey) (Account, error) {
	var a Account
	err := c.inTx(func(tx *sql.Tx) error {
		var err error
		a, err = c.createAccount(tx, name, RoleSysop, key)
		if err != nil {
			return err
		}
		return c.audit(tx, nil, "account.create_sysop", a.Name, "från serverkommando")
	})
	return a, err
}

// createAccount lägger upp kontot med dess första nyckel och sätter
// läsmärken så att gammal historik inte räknas som "Sedan sist".
func (c *Core) createAccount(tx *sql.Tx, name string, role Role, key ssh.PublicKey) (Account, error) {
	clean, nameKey, err := CleanName(name)
	if err != nil {
		return Account{}, err
	}
	var taken bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM accounts WHERE name_key = ?)`, nameKey).Scan(&taken); err != nil {
		return Account{}, err
	}
	if taken {
		return Account{}, ErrNameTaken
	}
	now := c.unix()
	res, err := tx.Exec(`INSERT INTO accounts (name, name_key, role, created_at) VALUES (?, ?, ?, ?)`,
		clean, nameKey, role, now)
	if err != nil {
		return Account{}, err
	}
	id, _ := res.LastInsertId()
	if err := c.addKey(tx, id, key, "första nyckeln"); err != nil {
		return Account{}, err
	}
	_, err = tx.Exec(`
		INSERT INTO read_markers (account_id, channel_id, last_read_id)
		SELECT ?, c.id, COALESCE((SELECT MAX(id) FROM messages WHERE channel_id = c.id), 0)
		FROM channels c`, id)
	if err != nil {
		return Account{}, err
	}
	return Account{ID: id, Name: clean, Role: role, CreatedAt: time.Unix(now, 0)}, nil
}

func (c *Core) addKey(tx *sql.Tx, accountID int64, key ssh.PublicKey, label string) error {
	fp := Fingerprint(key)
	var used bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM ssh_keys WHERE fingerprint = ?)`, fp).Scan(&used); err != nil {
		return err
	}
	if used {
		return ErrKeyInUse
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	_, err := tx.Exec(`INSERT INTO ssh_keys (account_id, fingerprint, public_key, label, created_at) VALUES (?, ?, ?, ?, ?)`,
		accountID, fp, line, label, c.unix())
	return err
}

type Key struct {
	ID          int64
	Fingerprint string
	Label       string
	CreatedAt   time.Time
	LastUsedAt  time.Time // nollvärde = aldrig använd
}

// Keys listar aktörens egna nycklar.
func (c *Core) Keys(actorID int64) ([]Key, error) {
	if _, err := c.active(c.db, actorID); err != nil {
		return nil, err
	}
	rows, err := c.db.Query(`
		SELECT id, fingerprint, label, created_at, COALESCE(last_used_at, 0)
		FROM ssh_keys WHERE account_id = ? ORDER BY id`, actorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []Key
	for rows.Next() {
		var k Key
		var created, used int64
		if err := rows.Scan(&k.ID, &k.Fingerprint, &k.Label, &created, &used); err != nil {
			return nil, err
		}
		k.CreatedAt = time.Unix(created, 0)
		if used > 0 {
			k.LastUsedAt = time.Unix(used, 0)
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// RemoveKey tar bort en av aktörens egna nycklar och bryter sessioner
// som är inloggade med den. Den sista nyckeln går inte att ta bort.
func (c *Core) RemoveKey(actorID, keyID int64) error {
	var fp string
	err := c.inTx(func(tx *sql.Tx) error {
		if _, err := c.active(tx, actorID); err != nil {
			return err
		}
		err := tx.QueryRow(`SELECT fingerprint FROM ssh_keys WHERE id = ? AND account_id = ?`, keyID, actorID).Scan(&fp)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM ssh_keys WHERE account_id = ?`, actorID).Scan(&count); err != nil {
			return err
		}
		if count <= 1 {
			return ErrLastKey
		}
		if _, err := tx.Exec(`DELETE FROM ssh_keys WHERE id = ?`, keyID); err != nil {
			return err
		}
		return c.audit(tx, &actorID, "key.remove", fp, "")
	})
	if err == nil {
		c.opts.Notifier.KeyRemoved(fp)
	}
	return err
}

// Accounts listar alla konton. Bara för sysop.
func (c *Core) Accounts(actorID int64) ([]Account, error) {
	if _, err := c.sysop(c.db, actorID); err != nil {
		return nil, err
	}
	rows, err := c.db.Query(`SELECT ` + accountColumns + ` FROM accounts ORDER BY name_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

// DisableAccount stänger av ett konto och bryter dess sessioner.
// Bara för sysop, och ingen kan stänga av sig själv.
func (c *Core) DisableAccount(actorID, targetID int64, reason string) error {
	if actorID == targetID {
		return ErrSelf
	}
	err := c.setDisabled(actorID, targetID, true, sanitize.Line(reason))
	if err == nil {
		c.opts.Notifier.AccountDisabled(targetID)
	}
	return err
}

// EnableAccount öppnar ett avstängt konto igen. Bara för sysop.
func (c *Core) EnableAccount(actorID, targetID int64) error {
	return c.setDisabled(actorID, targetID, false, "")
}

func (c *Core) setDisabled(actorID, targetID int64, disabled bool, reason string) error {
	return c.inTx(func(tx *sql.Tx) error {
		if _, err := c.sysop(tx, actorID); err != nil {
			return err
		}
		target, err := scanAccount(tx.QueryRow(`SELECT `+accountColumns+` FROM accounts WHERE id = ?`, targetID))
		if err != nil {
			return err
		}
		action, when := "account.enable", any(nil)
		if disabled {
			action, when = "account.disable", c.unix()
		}
		if _, err := tx.Exec(`UPDATE accounts SET disabled_at = ? WHERE id = ?`, when, targetID); err != nil {
			return err
		}
		return c.audit(tx, &actorID, action, target.Name, reason)
	})
}

// SetChime väljer om terminalen ska ge en signal när någon annan ringer
// upp. Valet följer kontot.
func (c *Core) SetChime(actorID int64, on bool) (Account, error) {
	a, err := c.active(c.db, actorID)
	if err != nil {
		return a, err
	}
	if _, err := c.db.Exec(`UPDATE accounts SET chime = ? WHERE id = ?`, on, actorID); err != nil {
		return a, err
	}
	a.Chime = on
	return a, nil
}

// SetHideTyping väljer om andra ska få se vad kontot skriver i chatten
// medan det skriver. Valet gäller det egna kontot och alla dess enheter.
func (c *Core) SetHideTyping(actorID int64, hide bool) (Account, error) {
	a, err := c.active(c.db, actorID)
	if err != nil {
		return a, err
	}
	if _, err := c.db.Exec(`UPDATE accounts SET hide_typing = ? WHERE id = ?`, hide, actorID); err != nil {
		return a, err
	}
	a.HideTyping = hide
	return a, nil
}

// AccountFromServer slår upp ett konto efter namn. Den är till för
// kommandon som körs på servern, där det inte finns någon inloggad.
func (c *Core) AccountFromServer(name string) (Account, error) {
	_, key, err := CleanName(name)
	if err != nil {
		return Account{}, ErrNotFound
	}
	return scanAccount(c.db.QueryRow(`SELECT `+accountColumns+` FROM accounts WHERE name_key = ?`, key))
}

// AccountNamesFromServer ger namnen på alla konton som inte är avstängda.
func (c *Core) AccountNamesFromServer() ([]string, error) {
	rows, err := c.db.Query(`SELECT name FROM accounts WHERE disabled_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}
