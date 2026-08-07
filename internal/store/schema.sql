CREATE TABLE IF NOT EXISTS contacts (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    first_name  TEXT    NOT NULL,
    last_name   TEXT    NOT NULL,
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL
);

-- No CHECK on `type`: the wire vocabulary the Gigaset protocol accepts is
-- wider than this app exposes today (see docs/protocol-notes.md) and is
-- validated in Go (see contacts.go's validTypes) rather than the schema,
-- so adding a type is a one-file change, not a migration.
CREATE TABLE IF NOT EXISTS contact_numbers (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    contact_id     INTEGER NOT NULL REFERENCES contacts(id) ON DELETE CASCADE,
    position       INTEGER NOT NULL,
    type           TEXT    NOT NULL,
    number         TEXT    NOT NULL, -- exactly as the admin typed it
    number_digits  TEXT    NOT NULL  -- number with non-digits stripped, computed in Go at write time; see FindByNumber
);

CREATE INDEX IF NOT EXISTS idx_contact_numbers_contact ON contact_numbers(contact_id, position);
-- Reverse lookup (an incoming call's caller ID) is the phone-facing hot path.
CREATE INDEX IF NOT EXISTS idx_contact_numbers_digits ON contact_numbers(number_digits);
