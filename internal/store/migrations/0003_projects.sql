-- Funktioner som sysop slår av och på per konto. En rad som saknas
-- betyder funktionens standardvärde (se core/features.go).
CREATE TABLE account_features (
  account_id INTEGER NOT NULL REFERENCES accounts(id),
  feature    TEXT NOT NULL,
  enabled    INTEGER NOT NULL,
  PRIMARY KEY (account_id, feature)
);

-- Ett projekt är ett Git-arkiv på disk (projects/<id>.git i data_dir)
-- med medlemmar och en egen kanal.
CREATE TABLE projects (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,  -- återanvänds aldrig, eftersom det är arkivets namn på disk
  name        TEXT NOT NULL UNIQUE,               -- gemener a-z, siffror, - och _
  description TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL
);

CREATE TABLE project_members (
  project_id INTEGER NOT NULL REFERENCES projects(id),
  account_id INTEGER NOT NULL REFERENCES accounts(id),
  role       TEXT NOT NULL CHECK (role IN ('owner','write','read')),
  created_at INTEGER NOT NULL,
  PRIMARY KEY (project_id, account_id)
);
CREATE INDEX project_members_account ON project_members(account_id);

-- Det som hänt i projektet, för "Sedan sist".
CREATE TABLE project_events (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id INTEGER NOT NULL REFERENCES projects(id),
  account_id INTEGER NOT NULL REFERENCES accounts(id),
  kind       TEXT NOT NULL,              -- push
  ref        TEXT NOT NULL DEFAULT '',   -- grenen
  commits    INTEGER NOT NULL DEFAULT 0,
  summary    TEXT NOT NULL DEFAULT '',   -- rubriken på den senaste commiten
  created_at INTEGER NOT NULL
);
CREATE INDEX project_events_project ON project_events(project_id, id);

CREATE TABLE project_markers (
  account_id    INTEGER NOT NULL REFERENCES accounts(id),
  project_id    INTEGER NOT NULL REFERENCES projects(id),
  last_event_id INTEGER NOT NULL,
  PRIMARY KEY (account_id, project_id)
);

-- En kanal med project_id hör till projektet och syns bara för dess
-- medlemmar. NULL är en vanlig kanal som alla ser.
ALTER TABLE channels ADD COLUMN project_id INTEGER REFERENCES projects(id);
