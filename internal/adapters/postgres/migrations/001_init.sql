CREATE TABLE charges (
    id           TEXT PRIMARY KEY,
    streamer_id  TEXT NOT NULL,
    donor_name   TEXT NOT NULL,
    message      TEXT NOT NULL,
    asset        TEXT NOT NULL,
    amount_units BIGINT NOT NULL,
    reference    TEXT NOT NULL UNIQUE,
    status       TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL,
    expires_at   TIMESTAMPTZ NOT NULL,
    paid_at      TIMESTAMPTZ,
    signature    TEXT
);

CREATE TABLE donations (
    signature     TEXT PRIMARY KEY,
    charge_id     TEXT REFERENCES charges(id),
    streamer_id   TEXT NOT NULL,
    donor_name    TEXT NOT NULL,
    message       TEXT NOT NULL,
    asset         TEXT NOT NULL,
    amount_units  BIGINT NOT NULL,
    anonymous     BOOLEAN NOT NULL,
    below_minimum BOOLEAN NOT NULL,
    slot          BIGINT NOT NULL,
    block_time    TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL
);

-- Outbox: an alert row is written in the same transaction as its donation.
CREATE TABLE alerts (
    id                TEXT PRIMARY KEY,
    streamer_id       TEXT NOT NULL,
    signature         TEXT UNIQUE REFERENCES donations(signature),
    donor_name        TEXT NOT NULL,
    message           TEXT NOT NULL,
    asset             TEXT NOT NULL,
    amount_units      BIGINT NOT NULL,
    anonymous         BOOLEAN NOT NULL,
    test              BOOLEAN NOT NULL DEFAULT FALSE,
    tier              TEXT NOT NULL,
    status            TEXT NOT NULL,
    audio_url         TEXT,
    audio_mime        TEXT,
    audio_duration_ms INTEGER,
    created_at        TIMESTAMPTZ NOT NULL,
    updated_at        TIMESTAMPTZ NOT NULL
);
CREATE INDEX alerts_status_created ON alerts (status, created_at, id);

CREATE TABLE chain_cursors (
    address    TEXT PRIMARY KEY,
    signature  TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
