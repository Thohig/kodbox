-- Var en medlems egen brevlåda finns. Applösenordet ligger krypterat i
-- secrets (kind = 'mail'). Inga brev lagras i Kodbox.
CREATE TABLE mail_accounts (
  account_id INTEGER PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  address    TEXT NOT NULL,
  name       TEXT NOT NULL DEFAULT '',
  username   TEXT NOT NULL,
  imap_host  TEXT NOT NULL,
  imap_port  INTEGER NOT NULL,
  smtp_host  TEXT NOT NULL,
  smtp_port  INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);
