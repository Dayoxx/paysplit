-- One row per split run. UNIQUE (user_id, cycle_date) is what stops
-- the same pay cycle from running twice, however it was triggered.
CREATE TABLE split_runs (
    id           BIGSERIAL   PRIMARY KEY,
    user_id      BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    cycle_date   DATE        NOT NULL,
    triggered_by TEXT        NOT NULL CHECK (triggered_by IN ('auto', 'manual', 'pay_in')),
    total_amount BIGINT      NOT NULL CHECK (total_amount > 0),
    status       TEXT        NOT NULL DEFAULT 'running'
                 CHECK (status IN ('running', 'completed', 'partial', 'failed')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, cycle_date)
);

-- One row per payment a run makes. "reference" is UNIQUE, so a retry
-- reuses the same transfer instead of creating a second one.
CREATE TABLE transfers (
    id                 BIGSERIAL   PRIMARY KEY,
    split_run_id       BIGINT      NOT NULL REFERENCES split_runs(id),
    destination        TEXT        NOT NULL CHECK (destination IN ('beneficiary', 'savings')),
    beneficiary_id     BIGINT      REFERENCES beneficiaries(id),
    amount             BIGINT      NOT NULL CHECK (amount > 0),
    reference          TEXT        NOT NULL UNIQUE,
    status             TEXT        NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('pending', 'success', 'failed')),
    provider_reference TEXT,
    failure_reason     TEXT,
    attempts           INTEGER     NOT NULL DEFAULT 0,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX transfers_run_idx ON transfers(split_run_id);

-- In-app notifications shown on the dashboard.
CREATE TABLE notifications (
    id         BIGSERIAL   PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind       TEXT        NOT NULL,
    title      TEXT        NOT NULL,
    body       TEXT        NOT NULL,
    read_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX notifications_user_idx ON notifications(user_id, created_at DESC);