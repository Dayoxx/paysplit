ALTER TABLE notifications
    ADD COLUMN emailed_at         TIMESTAMPTZ,
    ADD COLUMN email_attempts     INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN email_last_attempt TIMESTAMPTZ;

-- Notifications that exist now were never meant to be emailed.
UPDATE notifications SET emailed_at = now();

CREATE INDEX notifications_unsent_idx ON notifications (id) WHERE emailed_at IS NULL;