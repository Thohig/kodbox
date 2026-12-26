-- Den som inte vill att andra ska se vad den skriver i chatten medan
-- den skriver kan dölja det. Valet följer kontot.
ALTER TABLE accounts ADD COLUMN hide_typing INTEGER NOT NULL DEFAULT 0;
