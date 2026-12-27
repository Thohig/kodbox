-- Filarean. En area är en mapp med filer. De vanliga areorna skapas av
-- sysop och syns för alla. En area med project_id hör till projektet
-- och syns bara för dess medlemmar; den skapas när den först behövs och
-- heter som projektet, så name är tomt för den.
CREATE TABLE file_areas (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  name        TEXT NOT NULL DEFAULT '',   -- gemener a-z, siffror, - och _; används i sökvägen för sftp
  description TEXT NOT NULL DEFAULT '',
  project_id  INTEGER REFERENCES projects(id),
  created_at  INTEGER NOT NULL
);
CREATE UNIQUE INDEX file_areas_name ON file_areas(name) WHERE project_id IS NULL;
CREATE UNIQUE INDEX file_areas_project ON file_areas(project_id) WHERE project_id IS NOT NULL;

-- En fil i en area. Innehållet ligger på disk (files/<blob> i
-- data_dir), inte i databasen.
CREATE TABLE files (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  area_id     INTEGER NOT NULL REFERENCES file_areas(id),
  name        TEXT NOT NULL,
  name_key    TEXT NOT NULL,              -- namnet i gemener: två filer i en area får inte skilja sig bara i skiftläge
  blob        TEXT NOT NULL UNIQUE,       -- filens namn på disk
  size        INTEGER NOT NULL,
  sha256      TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  account_id  INTEGER NOT NULL REFERENCES accounts(id),  -- den som laddade upp
  approved    INTEGER NOT NULL DEFAULT 1, -- 0 = väntar på sysop, syns bara för uppladdaren och sysop
  downloads   INTEGER NOT NULL DEFAULT 0,
  created_at  INTEGER NOT NULL,
  UNIQUE (area_id, name_key)
);
CREATE INDEX files_account ON files(account_id);

-- "Nytt sedan sist" i filarean: den senaste filen kontot har sett.
CREATE TABLE file_markers (
  account_id   INTEGER PRIMARY KEY REFERENCES accounts(id),
  last_file_id INTEGER NOT NULL
);
