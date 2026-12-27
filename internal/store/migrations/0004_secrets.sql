-- Hemligheter som Kodbox använder åt en medlem, till exempel en
-- GitHub-token eller ett applösenord för e-post. sealed är krypterad
-- med serverns nyckelfil, som ligger utanför databasen. hint är de
-- sista tecknen, så att medlemmen känner igen vilken det är.
CREATE TABLE secrets (
  account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL,              -- github, mail
  sealed     BLOB NOT NULL,
  hint       TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  PRIMARY KEY (account_id, kind)
);
