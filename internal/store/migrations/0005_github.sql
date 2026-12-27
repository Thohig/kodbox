-- Ett projekt kan kopplas till ett arkiv på GitHub, "ägare/namn".
ALTER TABLE projects ADD COLUMN github_repo TEXT NOT NULL DEFAULT '';

-- Vem medlemmen är på GitHub, så som GitHub svarade när token lades in.
-- Används för att commits från editorn ska stå i medlemmens namn där.
CREATE TABLE github_identities (
  account_id INTEGER PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  login      TEXT NOT NULL,
  user_id    INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);
