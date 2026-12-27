-- Anslagstavlan: en gemensam tavla med lappar som går att svara på.
CREATE TABLE notes (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  account_id INTEGER NOT NULL REFERENCES accounts(id),
  title      TEXT NOT NULL,
  body       TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  edited_at  INTEGER,                    -- NULL = aldrig ändrad
  active_at  INTEGER NOT NULL,           -- när lappen eller det senaste svaret skrevs; avgör ordningen och när den är gammal
  pinned_at  INTEGER                     -- NULL = inte fäst överst
);
CREATE INDEX notes_active ON notes(active_at);

CREATE TABLE note_replies (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  note_id    INTEGER NOT NULL REFERENCES notes(id),
  account_id INTEGER NOT NULL REFERENCES accounts(id),
  body       TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  edited_at  INTEGER
);
CREATE INDEX note_replies_note ON note_replies(note_id, id);

-- Vad kontot har läst: lapparna det har öppnat, och hur långt i svaren.
CREATE TABLE note_reads (
  account_id    INTEGER NOT NULL REFERENCES accounts(id),
  note_id       INTEGER NOT NULL REFERENCES notes(id),
  last_reply_id INTEGER NOT NULL,
  PRIMARY KEY (account_id, note_id)
);
