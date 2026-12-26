-- Alla tider är Unix-tid i sekunder (UTC).

CREATE TABLE accounts (
  id          INTEGER PRIMARY KEY,
  name        TEXT NOT NULL,
  name_key    TEXT NOT NULL UNIQUE,      -- normaliserat, gemener: "Åsa" = "åsa"
  role        TEXT NOT NULL CHECK (role IN ('sysop','member')),
  disabled_at INTEGER,
  created_at  INTEGER NOT NULL
);

CREATE TABLE ssh_keys (
  id           INTEGER PRIMARY KEY,
  account_id   INTEGER NOT NULL REFERENCES accounts(id),
  fingerprint  TEXT NOT NULL UNIQUE,     -- SHA256:... av den publika nyckeln
  public_key   TEXT NOT NULL,            -- authorized_keys-format
  label        TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER
);
CREATE INDEX ssh_keys_account ON ssh_keys(account_id);

CREATE TABLE invite_codes (
  id          INTEGER PRIMARY KEY,
  code_hash   TEXT NOT NULL UNIQUE,      -- SHA-256 av koden, koden själv sparas aldrig
  created_by  INTEGER REFERENCES accounts(id),   -- NULL = skapad med kommando på servern
  for_account INTEGER REFERENCES accounts(id),   -- satt = koden lägger en ny nyckel på kontot
  created_at  INTEGER NOT NULL,
  expires_at  INTEGER NOT NULL,
  used_at     INTEGER,
  used_by     INTEGER REFERENCES accounts(id)
);

CREATE TABLE channels (
  id         INTEGER PRIMARY KEY,
  name       TEXT NOT NULL UNIQUE,
  topic      TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);

CREATE TABLE messages (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,  -- stigande, används för "Sedan sist"
  channel_id INTEGER NOT NULL REFERENCES channels(id),
  account_id INTEGER NOT NULL REFERENCES accounts(id),
  body       TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  deleted_at INTEGER,
  deleted_by INTEGER REFERENCES accounts(id)
);
CREATE INDEX messages_channel ON messages(channel_id, id);

CREATE TABLE read_markers (
  account_id   INTEGER NOT NULL REFERENCES accounts(id),
  channel_id   INTEGER NOT NULL REFERENCES channels(id),
  last_read_id INTEGER NOT NULL,
  PRIMARY KEY (account_id, channel_id)
);

CREATE TABLE audit_log (
  id         INTEGER PRIMARY KEY,
  actor_id   INTEGER REFERENCES accounts(id),    -- NULL = kommando på servern
  action     TEXT NOT NULL,                      -- t.ex. invite.create, account.disable
  target     TEXT NOT NULL,
  detail     TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);

INSERT INTO channels (name, topic, created_at)
VALUES ('allmänt', 'Allt möjligt', unixepoch());
