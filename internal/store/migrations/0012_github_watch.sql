-- Bevakning av projektets arkiv på GitHub: servern hämtar själv, med
-- ägarens token, och skriver nya commits i projektets kanal.
ALTER TABLE projects ADD COLUMN github_watch INTEGER NOT NULL DEFAULT 0;

-- Varför bevakningen inte fungerar just nu. Tomt = inget känt fel.
ALTER TABLE projects ADD COLUMN github_watch_error TEXT NOT NULL DEFAULT '';
