-- Kommandot som projektets kör-knapp kör. Bara ägaren ändrar det. Tomt
-- betyder att knappen inte gör något.
ALTER TABLE projects ADD COLUMN run_command TEXT NOT NULL DEFAULT '';

-- En körning av kommandot i en engångscontainer. Raden skapas när
-- körningen startar och fylls i när den är klar. En rad utan
-- finished_at som är äldre än tidsgränsen är en körning som gick
-- förlorad, till exempel för att servern startades om.
CREATE TABLE project_runs (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id  INTEGER NOT NULL REFERENCES projects(id),
  account_id  INTEGER NOT NULL REFERENCES accounts(id),
  ref         TEXT NOT NULL,              -- grenen
  commit_hash TEXT NOT NULL,
  command     TEXT NOT NULL,              -- så som det var när körningen startade
  started_at  INTEGER NOT NULL,
  finished_at INTEGER,
  exit_code   INTEGER,
  timed_out   INTEGER NOT NULL DEFAULT 0,
  duration_ms INTEGER NOT NULL DEFAULT 0,
  output      TEXT NOT NULL DEFAULT ''    -- slutet av utskriften, rensad från styrkoder
);
CREATE INDEX project_runs_project ON project_runs(project_id, id);

-- Rader under en chattrad, till exempel slutet av en körnings utskrift.
ALTER TABLE messages ADD COLUMN detail TEXT NOT NULL DEFAULT '';
