-- Den som vill hör terminalens signal när någon ringer upp Kodbox.
-- Valet följer kontot.
ALTER TABLE accounts ADD COLUMN chime INTEGER NOT NULL DEFAULT 0;
