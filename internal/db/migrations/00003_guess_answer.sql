-- +goose Up
-- A guess that is a yes/no question stores the referee's answer. Other
-- guesses leave it empty. Old binaries never write it and do not read it, so
-- this stays compatible during a rolling update.
ALTER TABLE guesses ADD COLUMN answer text CHECK (answer IN ('yes', 'no', 'irrelevant'));

-- +goose Down
ALTER TABLE guesses DROP COLUMN answer;
