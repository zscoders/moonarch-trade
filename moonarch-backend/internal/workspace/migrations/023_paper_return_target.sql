-- +goose Up
ALTER TABLE paper_positions DROP CONSTRAINT paper_positions_exit_profile_check,
    ADD CHECK (exit_profile IN ('micro/1','paper-growth/1','paper-growth/2'));

-- +goose Down
ALTER TABLE paper_positions DROP CONSTRAINT paper_positions_exit_profile_check,
    ADD CHECK (exit_profile IN ('micro/1','paper-growth/1'));
