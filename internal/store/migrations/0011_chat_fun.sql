-- Tärning, slantsingling, omröstningar och emotes i chatten.
-- kind säger vad raden är: '' = vanlig text, annars 'emote', 'dice',
-- 'coin' eller 'poll'. Bara servern sätter den, så ett slag går inte att
-- låtsas genom att skriva det som text.
ALTER TABLE messages ADD COLUMN kind TEXT NOT NULL DEFAULT '';

CREATE TABLE polls (
  message_id INTEGER PRIMARY KEY REFERENCES messages(id),
  closed_at  INTEGER                      -- NULL = pågår, så länge den inte är för gammal
);
CREATE TABLE poll_options (
  message_id INTEGER NOT NULL REFERENCES polls(message_id),
  number     INTEGER NOT NULL,            -- 1, 2, 3 ...
  text       TEXT NOT NULL,
  PRIMARY KEY (message_id, number)
);
CREATE TABLE poll_votes (
  message_id INTEGER NOT NULL REFERENCES polls(message_id),
  account_id INTEGER NOT NULL REFERENCES accounts(id),
  number     INTEGER NOT NULL,
  PRIMARY KEY (message_id, account_id)    -- en röst per konto
);
