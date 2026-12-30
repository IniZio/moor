-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION task_box_start() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF EXISTS (SELECT 1 FROM boxes b WHERE b.id = NEW.box_id AND b.state IN ('running', 'asleep')
		AND (b.task_id IS DISTINCT FROM NEW.id OR b.machine_id IS DISTINCT FROM NEW.machine_id)) THEN
		RAISE EXCEPTION 'task % starts outside Box %', NEW.id, NEW.box_id USING ERRCODE = 'check_violation';
	END IF;
	RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER task_box_start BEFORE UPDATE OF state ON tasks FOR EACH ROW
	WHEN (NEW.box_id IS NOT NULL AND OLD.state = 'queued' AND NEW.state = 'starting') EXECUTE FUNCTION task_box_start();
