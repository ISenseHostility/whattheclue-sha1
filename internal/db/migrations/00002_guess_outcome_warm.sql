-- +goose Up
-- A guess that is on the right track for a part the player has not uncovered
-- yet is recorded as 'warm'. Old binaries never write it and show it as a
-- plain miss, so this stays compatible during a rolling update.
ALTER TABLE guesses DROP CONSTRAINT guesses_outcome_check;
ALTER TABLE guesses ADD CONSTRAINT guesses_outcome_check CHECK (outcome IN ('discovered', 'none', 'already', 'warm'));

-- +goose Down
UPDATE guesses SET outcome = 'none' WHERE outcome = 'warm';
ALTER TABLE guesses DROP CONSTRAINT guesses_outcome_check;
ALTER TABLE guesses ADD CONSTRAINT guesses_outcome_check CHECK (outcome IN ('discovered', 'none', 'already'));
