-- +goose Up
-- Project only the fields needed by the live sampler. Historical quotes retain
-- their original watermarks and never need to be scheduled again.
CREATE TABLE research_exit_inputs (
 screen_id bigint PRIMARY KEY REFERENCES token_security_snapshots(id),
 observed_at timestamptz NOT NULL,
 mint text NOT NULL,
 quantity text NOT NULL
);
CREATE INDEX research_exit_inputs_time ON research_exit_inputs(observed_at,screen_id);

-- +goose StatementBegin
CREATE FUNCTION schedule_research_exit() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 entry jsonb := NEW.evidence#>'{quotes,0,order}';
BEGIN
 IF entry->>'InputMint'='EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v' AND
    entry->>'OutputMint'=NEW.mint AND entry->>'InAmount'='1000000' AND
    entry->>'OtherAmountThreshold' ~ '^[1-9][0-9]{0,19}$' THEN
  INSERT INTO research_exit_inputs VALUES(NEW.id,NEW.observed_at,NEW.mint,entry->>'OtherAmountThreshold');
 END IF;
 RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER schedule_research_exit AFTER INSERT ON token_security_snapshots
FOR EACH ROW EXECUTE FUNCTION schedule_research_exit();

INSERT INTO research_exit_inputs
SELECT id,observed_at,mint,evidence#>>'{quotes,0,order,OtherAmountThreshold}'
FROM token_security_snapshots
WHERE observed_at>now()-interval '195 seconds'
 AND evidence#>>'{quotes,0,order,InputMint}'='EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v'
 AND evidence#>>'{quotes,0,order,OutputMint}'=mint AND evidence#>>'{quotes,0,order,InAmount}'='1000000'
 AND evidence#>>'{quotes,0,order,OtherAmountThreshold}' ~ '^[1-9][0-9]{0,19}$'
ON CONFLICT DO NOTHING;

-- A specific replay cohort can request one fresh screen per discovery after
-- a fixed watermark. A committed successor satisfies the request on restart.
CREATE TABLE research_rescreen_requests (
 discovery bigint PRIMARY KEY REFERENCES market_events(sequence),
 after_screen bigint NOT NULL CHECK(after_screen>=0)
);
-- +goose Down
DROP TABLE research_rescreen_requests;
DROP TRIGGER schedule_research_exit ON token_security_snapshots;
DROP FUNCTION schedule_research_exit();
DROP TABLE research_exit_inputs;
