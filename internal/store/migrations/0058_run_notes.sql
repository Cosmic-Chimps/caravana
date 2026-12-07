-- Task jjg7: a note beside the outcome of a command that ran.
--
-- note holds what Caravana says about a success it could not fully confirm: a
-- command that exited 0 without printing in an image with no shell. It goes
-- with the action (reason is for a scale step's why) and with a schedule's ok
-- run (error is for failures only). Empty means no note.
ALTER TABLE app_actions ADD COLUMN note TEXT NOT NULL DEFAULT '';
ALTER TABLE schedule_runs ADD COLUMN note TEXT NOT NULL DEFAULT '';
