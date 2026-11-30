-- Feature 066: keep images current.
--
-- app_image_updates holds, per app, what the owner chose for updating its
-- images. It lives beside the app document and not in it, so no revision
-- moves, and it is deleted with the app. A row exists only once the owner saved
-- the settings; an app without one reads as {auto: off, hour: any, versions: none}.
--   auto     'off' (the default), 'tag' (when a tag moved) or 'patch' (when a tag
--            moved or a newer patch version exists)
--   hour     the UTC hour automatic updates run in; NULL: any hour
--   versions JSON {service: "patch"|"minor"}: the services that look for newer
--            version tags, and how far; a service not listed gets none
CREATE TABLE app_image_updates (
  app_id   TEXT PRIMARY KEY REFERENCES apps (id) ON DELETE CASCADE,
  auto     TEXT NOT NULL DEFAULT 'off' CHECK (auto IN ('off', 'tag', 'patch')),
  hour     INTEGER CHECK (hour BETWEEN 0 AND 23),
  versions TEXT NOT NULL DEFAULT '{}'
) STRICT;

-- image_candidates: a newer image for one service of an app's live deployment,
-- found by the daily check or by Check now. One row per service.
--   kind          'tag' (the stored tag moved), 'patch' or 'minor' (a newer version tag)
--   current       the live pinned image (repo@sha256:...)
--   ref           the image to write in the app: the stored one (tag) or with the newer tag
--   image         the candidate pinned (repo@sha256:...): what was scanned and is deployed
--   found_at      when this image was first seen as the candidate
--   failed_image  the newest candidate whose update failed; never applied again on its own
--                 until the tag points at another image
CREATE TABLE image_candidates (
  app_id       TEXT NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
  service      TEXT NOT NULL,
  kind         TEXT NOT NULL CHECK (kind IN ('tag', 'patch', 'minor')),
  current      TEXT NOT NULL,
  ref          TEXT NOT NULL,
  image        TEXT NOT NULL,
  found_at     TEXT NOT NULL,
  failed_image TEXT NOT NULL DEFAULT '',
  failed_at    TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (app_id, service)
) STRICT;

-- The update a deployment made, as JSON (app.ImageUpdate); NULL for every other
-- deployment and for those recorded before.
ALTER TABLE deployments ADD COLUMN image_update TEXT;

-- scan_runs gains the trigger 'candidate': the scan of a candidate image. SQLite
-- can't change a CHECK, so the table is made again with the same columns, its
-- rows copied and its indexes put back, as 0022, 0036 and 0048 did. Nothing
-- references scan_runs and it references nothing.
CREATE TABLE scan_runs_new (
  id         TEXT PRIMARY KEY,
  image      TEXT NOT NULL,                 -- '' for the install's database run
  trigger    TEXT NOT NULL CHECK (trigger IN ('install', 'deploy', 'daily', 'owner', 'gate', 'candidate')),
  source     TEXT NOT NULL CHECK (source IN ('registry', 'sbom', 'database')),
  status     TEXT NOT NULL CHECK (status IN ('queued', 'running', 'ok', 'failed', 'skipped')),
  reason     TEXT NOT NULL DEFAULT '',
  scanner    TEXT NOT NULL DEFAULT '',
  db_built   TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  started_at TEXT NOT NULL DEFAULT '',
  ended_at   TEXT NOT NULL DEFAULT ''
) STRICT;

INSERT INTO scan_runs_new (id, image, trigger, source, status, reason, scanner, db_built, created_at, started_at, ended_at)
  SELECT id, image, trigger, source, status, reason, scanner, db_built, created_at, started_at, ended_at FROM scan_runs;

DROP TABLE scan_runs;
ALTER TABLE scan_runs_new RENAME TO scan_runs;
CREATE INDEX scan_runs_status ON scan_runs (status, created_at);
CREATE INDEX scan_runs_image ON scan_runs (image, created_at);
