-- +goose Up
CREATE SEQUENCE inbox_rev;

ALTER TABLE asks ADD COLUMN rev bigint NOT NULL DEFAULT nextval('inbox_rev');
ALTER TABLE blocked_requests ADD COLUMN rev bigint NOT NULL DEFAULT nextval('inbox_rev');
CREATE INDEX asks_rev ON asks (rev);
CREATE INDEX blocked_requests_rev ON blocked_requests (rev);

-- +goose StatementBegin
CREATE FUNCTION take_inbox_rev() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.rev := nextval('inbox_rev');
    RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER asks_rev BEFORE UPDATE OF answer, answered_at, superseded_at, decision, delivery, undelivered ON asks
    FOR EACH ROW
    WHEN ((OLD.answer, OLD.answered_at, OLD.superseded_at, OLD.decision, OLD.delivery, OLD.undelivered)
        IS DISTINCT FROM (NEW.answer, NEW.answered_at, NEW.superseded_at, NEW.decision, NEW.delivery, NEW.undelivered))
    EXECUTE FUNCTION take_inbox_rev();

CREATE TRIGGER blocked_requests_rev BEFORE UPDATE OF count, decision, decided_by, decided_at, reason, entry ON blocked_requests
    FOR EACH ROW
    WHEN ((OLD.count, OLD.decision, OLD.decided_by, OLD.decided_at, OLD.reason, OLD.entry)
        IS DISTINCT FROM (NEW.count, NEW.decision, NEW.decided_by, NEW.decided_at, NEW.reason, NEW.entry))
    EXECUTE FUNCTION take_inbox_rev();
