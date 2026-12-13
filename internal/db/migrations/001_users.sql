-- Users sign up with an email and a hashed password (never the plain password).
-- The app lowercases emails before saving, so "A@x.com" and "a@x.com" are one account.
CREATE TABLE users (
    id            BIGSERIAL   PRIMARY KEY,
    email         TEXT        NOT NULL UNIQUE,
    password_hash TEXT        NOT NULL,
    full_name     TEXT        NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Login sessions. We store a hash of the cookie token, so a leaked
-- database cannot be used to log in as someone.
CREATE TABLE sessions (
    token_hash TEXT        PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX sessions_user_id_idx ON sessions(user_id);

-- One KYC record per user. Only unverified users can't send money.
-- We keep the minimum: the result, not the full ID number.
CREATE TABLE kyc (
    user_id            BIGINT      PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    status             TEXT        NOT NULL DEFAULT 'not_started'
                       CHECK (status IN ('not_started', 'pending', 'verified', 'failed')),
    id_type            TEXT        CHECK (id_type IN ('BVN', 'NIN')),
    provider_reference TEXT,
    verified_at        TIMESTAMPTZ,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);