-- Which day of the month the user's pay cycle runs (1-28 avoids short months).
ALTER TABLE users
    ADD COLUMN pay_day SMALLINT NOT NULL DEFAULT 28 CHECK (pay_day BETWEEN 1 AND 28);

-- People the user sends money to. We archive instead of deleting,
-- because past transfers still point at them.
CREATE TABLE beneficiaries (
    id             BIGSERIAL   PRIMARY KEY,
    user_id        BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name           TEXT        NOT NULL,
    bank_code      TEXT        NOT NULL,
    account_number TEXT        NOT NULL CHECK (account_number ~ '^[0-9]{10}$'),
    active         BOOLEAN     NOT NULL DEFAULT true,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, bank_code, account_number)
);

-- Split rules. Each rule sends money to one beneficiary OR to savings.
-- A rule can use a fixed amount (kobo), a percentage (basis points, 1000 = 10%), or both.
CREATE TABLE rules (
    id             BIGSERIAL   PRIMARY KEY,
    user_id        BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    destination    TEXT        NOT NULL CHECK (destination IN ('beneficiary', 'savings')),
    beneficiary_id BIGINT      REFERENCES beneficiaries(id),
    fixed_amount   BIGINT      NOT NULL DEFAULT 0 CHECK (fixed_amount >= 0),
    basis_points   INTEGER     NOT NULL DEFAULT 0 CHECK (basis_points BETWEEN 0 AND 10000),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (
        (destination = 'savings'     AND beneficiary_id IS NULL) OR
        (destination = 'beneficiary' AND beneficiary_id IS NOT NULL)
    ),
    CHECK (fixed_amount > 0 OR basis_points > 0)
);

CREATE INDEX rules_user_idx ON rules(user_id);