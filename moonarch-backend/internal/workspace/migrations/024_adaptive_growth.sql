-- +goose Up
ALTER TABLE paper_positions DROP CONSTRAINT paper_positions_exit_profile_check,
    ADD CHECK (exit_profile IN ('micro/1','paper-growth/1','paper-growth/2','adaptive-growth/1')),
    ADD COLUMN entry_cap_usd double precision CHECK (entry_cap_usd > 0 AND entry_cap_usd < 'Infinity'::float8);

-- +goose Down
ALTER TABLE paper_positions DROP CONSTRAINT paper_positions_exit_profile_check,
    ADD CHECK (exit_profile IN ('micro/1','paper-growth/1','paper-growth/2')),
    DROP COLUMN entry_cap_usd;
