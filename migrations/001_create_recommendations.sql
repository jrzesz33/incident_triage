CREATE TABLE IF NOT EXISTS recommendations (
    id                SERIAL      PRIMARY KEY,
    ticket_id         TEXT        NOT NULL UNIQUE,
    short_description TEXT        NOT NULL,
    alert_type        TEXT        NOT NULL CHECK (alert_type IN ('cpu', 'memory', 'storage')),
    recommendation    TEXT        NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
