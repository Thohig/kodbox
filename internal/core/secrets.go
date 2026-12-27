package core

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Vault krypterar hemligheter med en nyckel som ligger utanför
// databasen. Se paketet vault.
type Vault interface {
	Seal(text, bound string) ([]byte, error)
	Unseal(sealed []byte, bound string) (string, error)
}

// SecretKind är vad en hemlighet används till. Varje sort hör till en
// funktion, och går bara att lägga in och använda när den är påslagen
// för kontot.
type SecretKind string

const (
	SecretGitHub SecretKind = "github"
	SecretMail   SecretKind = "mail"
)

func (k SecretKind) feature() (Feature, bool) {
	switch k {
	case SecretGitHub:
		return FeatureGitHub, true
	case SecretMail:
		return FeatureMail, true
	}
	return "", false
}

// SecretInfo är det som får visas om en hemlighet: aldrig värdet.
type SecretInfo struct {
	Kind    SecretKind
	Hint    string // de sista tecknen
	Created time.Time
}

var (
	ErrNoVault      = errors.New("servern kan inte lagra hemligheter")
	ErrNoSecret     = errors.New("det finns ingen sådan hemlighet på kontot")
	ErrBadSecret    = errors.New("det där ser inte ut som en hemlighet: den får inte vara tom eller innehålla mellanslag")
	ErrSecretBroken = errors.New("hemligheten går inte att läsa längre, lägg in den igen")
)

const maxSecret = 4096

func secretBound(accountID int64, kind SecretKind) string {
	return strconv.FormatInt(accountID, 10) + "/" + string(kind)
}

// secretOwner kontrollerar att aktören får ha hemligheter av den sorten.
// En hemlighet hör alltid till aktören själv: ingen, inte heller sysop,
// kan lägga in, läsa eller använda någon annans.
func (c *Core) secretOwner(q querier, actorID int64, kind SecretKind) (Account, error) {
	f, ok := kind.feature()
	if !ok {
		return Account{}, ErrNoSecret
	}
	a, err := c.allowed(q, actorID, f)
	if err == nil && c.opts.Vault == nil {
		err = ErrNoVault
	}
	return a, err
}

// SetSecret lagrar aktörens hemlighet krypterad och ersätter den som
// fanns. Att det hände loggas, aldrig värdet.
func (c *Core) SetSecret(actorID int64, kind SecretKind, value string) error {
	value = strings.TrimSpace(value)
	// Applösenord visas ofta i grupper med mellanslag emellan.
	if kind == SecretMail {
		value = strings.ReplaceAll(value, " ", "")
	}
	if value == "" || len(value) > maxSecret || strings.ContainsFunc(value, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return ErrBadSecret
	}
	return c.inTx(func(tx *sql.Tx) error {
		a, err := c.secretOwner(tx, actorID, kind)
		if err != nil {
			return err
		}
		sealed, err := c.opts.Vault.Seal(value, secretBound(actorID, kind))
		if err != nil {
			return err
		}
		hint := ""
		if r := []rune(value); len(r) >= 12 {
			hint = string(r[len(r)-4:])
		}
		if _, err := tx.Exec(`
			INSERT INTO secrets (account_id, kind, sealed, hint, created_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (account_id, kind) DO UPDATE SET sealed = excluded.sealed, hint = excluded.hint, created_at = excluded.created_at`,
			actorID, string(kind), sealed, hint, c.unix()); err != nil {
			return err
		}
		return c.audit(tx, &actorID, "secret.set", a.Name, string(kind))
	})
}

// Secret ger aktörens egen hemlighet i klartext, för att använda den
// åt aktören just nu. Värdet får aldrig visas, loggas eller sparas.
func (c *Core) Secret(actorID int64, kind SecretKind) (string, error) {
	if _, err := c.secretOwner(c.db, actorID, kind); err != nil {
		return "", err
	}
	var sealed []byte
	err := c.db.QueryRow(`SELECT sealed FROM secrets WHERE account_id = ? AND kind = ?`, actorID, string(kind)).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoSecret
	}
	if err != nil {
		return "", err
	}
	value, err := c.opts.Vault.Unseal(sealed, secretBound(actorID, kind))
	if err != nil {
		return "", ErrSecretBroken
	}
	return value, nil
}

// SecretInfo säger om aktören har en hemlighet av sorten, utan att
// öppna den. Går att fråga även när funktionen är avslagen, så att
// medlemmen kan se och ta bort det som ligger kvar.
func (c *Core) SecretInfo(actorID int64, kind SecretKind) (SecretInfo, error) {
	if _, err := c.active(c.db, actorID); err != nil {
		return SecretInfo{}, err
	}
	info := SecretInfo{Kind: kind}
	var at int64
	err := c.db.QueryRow(`SELECT hint, created_at FROM secrets WHERE account_id = ? AND kind = ?`, actorID, string(kind)).Scan(&info.Hint, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return info, ErrNoSecret
	}
	info.Created = time.Unix(at, 0)
	return info, err
}

// DeleteSecret tar bort aktörens hemlighet. Det går alltid, även när
// funktionen har slagits av.
func (c *Core) DeleteSecret(actorID int64, kind SecretKind) error {
	return c.inTx(func(tx *sql.Tx) error {
		a, err := c.active(tx, actorID)
		if err != nil {
			return err
		}
		res, err := tx.Exec(`DELETE FROM secrets WHERE account_id = ? AND kind = ?`, actorID, string(kind))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNoSecret
		}
		if kind == SecretGitHub {
			if _, err := tx.Exec(`DELETE FROM github_identities WHERE account_id = ?`, actorID); err != nil {
				return err
			}
		}
		return c.audit(tx, &actorID, "secret.delete", a.Name, string(kind))
	})
}
