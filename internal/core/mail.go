package core

import (
	"database/sql"
	"errors"
)

// E-postklienten är valfri på servern (Options.Mail) och per medlem
// (funktionen E-post, av som standard). Varje medlem kopplar sin egen
// brevlåda. Inga brev lagras i Kodbox.

var (
	ErrMailOff     = errors.New("e-post är inte påslaget på den här servern")
	ErrNoMailSetup = errors.New("du har inte kopplat någon brevlåda")
)

// MailSettings är var en medlems brevlåda finns. Det motsvarar
// mail.Account, men core känner inte till det paketet.
type MailSettings struct {
	Address, Name, Username string
	IMAPHost                string
	IMAPPort                int
	SMTPHost                string
	SMTPPort                int
}

func (c *Core) mailUser(q querier, actorID int64) (Account, error) {
	a, err := c.allowed(q, actorID, FeatureMail)
	if err == nil && !c.opts.Mail {
		err = ErrMailOff
	}
	return a, err
}

// MailEnabled säger om aktören kan använda e-post alls.
func (c *Core) MailEnabled(actorID int64) error {
	_, err := c.mailUser(c.db, actorID)
	return err
}

// SetMail sparar aktörens brevlåda och applösenord. Den som anropar har
// redan provat att uppgifterna fungerar.
func (c *Core) SetMail(actorID int64, s MailSettings, password string) error {
	if _, err := c.mailUser(c.db, actorID); err != nil {
		return err
	}
	if err := c.SetSecret(actorID, SecretMail, password); err != nil {
		return err
	}
	_, err := c.db.Exec(`
		INSERT INTO mail_accounts (account_id, address, name, username, imap_host, imap_port, smtp_host, smtp_port, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (account_id) DO UPDATE SET address = excluded.address, name = excluded.name, username = excluded.username,
			imap_host = excluded.imap_host, imap_port = excluded.imap_port, smtp_host = excluded.smtp_host, smtp_port = excluded.smtp_port`,
		actorID, s.Address, s.Name, s.Username, s.IMAPHost, s.IMAPPort, s.SMTPHost, s.SMTPPort, c.unix())
	return err
}

// MailSettingsOf ger aktörens egen brevlåda, utan lösenord. Går att
// fråga även när funktionen är avslagen, så att det går att se och ta
// bort det som ligger kvar.
func (c *Core) MailSettingsOf(actorID int64) (MailSettings, error) {
	var s MailSettings
	if _, err := c.active(c.db, actorID); err != nil {
		return s, err
	}
	err := c.db.QueryRow(`SELECT address, name, username, imap_host, imap_port, smtp_host, smtp_port FROM mail_accounts WHERE account_id = ?`, actorID).
		Scan(&s.Address, &s.Name, &s.Username, &s.IMAPHost, &s.IMAPPort, &s.SMTPHost, &s.SMTPPort)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNoMailSetup
	}
	return s, err
}

// MailAccess är kontrollen före varje anrop till e-postservern. Den ger
// aktörens egen brevlåda och applösenord.
func (c *Core) MailAccess(actorID int64) (MailSettings, string, error) {
	if _, err := c.mailUser(c.db, actorID); err != nil {
		return MailSettings{}, "", err
	}
	s, err := c.MailSettingsOf(actorID)
	if err != nil {
		return s, "", err
	}
	password, err := c.Secret(actorID, SecretMail)
	if errors.Is(err, ErrNoSecret) {
		err = ErrNoMailSetup
	}
	return s, password, err
}

// DeleteMail kopplar loss aktörens brevlåda och tar bort applösenordet.
func (c *Core) DeleteMail(actorID int64) error {
	if _, err := c.active(c.db, actorID); err != nil {
		return err
	}
	res, err := c.db.Exec(`DELETE FROM mail_accounts WHERE account_id = ?`, actorID)
	if err != nil {
		return err
	}
	if err := c.DeleteSecret(actorID, SecretMail); err != nil && !errors.Is(err, ErrNoSecret) {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoMailSetup
	}
	return nil
}
