-- The id of the form that created an invite. A double tap sends the same
-- form twice at once; the UNIQUE index makes the second insert fail inside
-- its transaction, so one form creates one invite (the quota of 2 does not
-- come back). NULL for invites made without a form (tests, CLI).

-- +goose Up
ALTER TABLE invites ADD COLUMN request_key TEXT;
CREATE UNIQUE INDEX invites_request_key ON invites (request_key) WHERE request_key IS NOT NULL;

-- +goose Down
DROP INDEX invites_request_key;
ALTER TABLE invites DROP COLUMN request_key;
