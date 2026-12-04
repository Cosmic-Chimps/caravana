-- Feature 067: hardened container defaults.
--
-- app_docker_defaults lists the apps that run with Docker's default
-- capabilities instead of the documented minimum. It lives beside the app
-- document and not in it, so no revision moves, and it is deleted with the app.
-- The apps that exist when this migration runs keep how they ran, so they are
-- listed; an app that is not listed is hardened, which is what every app made
-- after this migration is (deploys, templates, previews, CI and Aspire need no
-- code of their own for it).
--   since  when the app was listed: the migration's time, or when its owner
--          turned hardening off
CREATE TABLE app_docker_defaults (
  app_id TEXT PRIMARY KEY REFERENCES apps (id) ON DELETE CASCADE,
  since  TEXT NOT NULL
) STRICT;

INSERT INTO app_docker_defaults (app_id, since)
  SELECT id, strftime('%Y-%m-%dT%H:%M:%fZ', 'now') FROM apps;

-- Whether a deployment ran the app's services with the documented minimum
-- (app.Deployment.Hardened): the deploy sets it from the app's setting, and the
-- translator, the export of a past deployment and a schedule's run read it back.
-- Every deployment recorded before this migration ran with Docker's defaults,
-- which is what the default 0 says.
ALTER TABLE deployments ADD COLUMN hardened INTEGER NOT NULL DEFAULT 0;
