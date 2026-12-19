CREATE TABLE simulated_transfers (
    reference      TEXT        PRIMARY KEY,
    amount         BIGINT      NOT NULL CHECK (amount > 0),
    account_number TEXT        NOT NULL,
    status         TEXT        NOT NULL CHECK (status IN ('Succeeded', 'Failed', 'Processing')),
    failure_reason TEXT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);