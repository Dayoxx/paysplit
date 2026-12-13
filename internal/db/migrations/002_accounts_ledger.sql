-- Each user has one collection account (salary lands here)
-- and one savings wallet. Note: there is NO balance column.
-- A balance is always calculated from the ledger.
CREATE TABLE accounts (
    id                      BIGSERIAL   PRIMARY KEY,
    user_id                 BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    type                    TEXT        NOT NULL CHECK (type IN ('collection', 'savings')),
    currency                TEXT        NOT NULL DEFAULT 'NGN',
    provider_account_number TEXT,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, type)
);

-- The ledger: every movement of money is one row. Amounts are in kobo.
-- Credits are positive, debits are negative.
-- "reference" is UNIQUE, so the same movement can never be recorded twice.
CREATE TABLE ledger_entries (
    id         BIGSERIAL   PRIMARY KEY,
    account_id BIGINT      NOT NULL REFERENCES accounts(id),
    amount     BIGINT      NOT NULL CHECK (amount <> 0),
    kind       TEXT        NOT NULL,
    reference  TEXT        NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ledger_entries_account_idx ON ledger_entries(account_id);

-- Make the ledger append-only: the database itself refuses edits and deletes.
CREATE FUNCTION forbid_ledger_changes() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'ledger_entries is append-only';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER ledger_no_update_delete
BEFORE UPDATE OR DELETE ON ledger_entries
FOR EACH ROW EXECUTE FUNCTION forbid_ledger_changes();