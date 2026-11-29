-- caravana: foreign_keys off
-- Microsoft Teams, Mattermost, Gotify and Pushover notification channels. A
-- channel may now be of kind 'teams', 'mattermost', 'gotify' or 'pushover'. The
-- priority of the last two and the server of Gotify are the kind's non-secret
-- settings, kept as JSON in the settings column 0037 added; the tokens and the
-- Pushover user key are not here: they live in the Nomad Variable
-- caravana/notifications/<id>.
--
-- SQLite can't change a CHECK constraint, so notification_channels is made
-- again, as 0037 did. Unlike 0037, this one runs with foreign keys off (the
-- first line; the runner turns them off around the transaction, as SQLite's
-- own guide for rebuilding a table says): notification_deliveries references
-- this table with ON DELETE CASCADE, so dropping the old table with
-- enforcement on would delete every delivery, and 0037's way around that (make
-- the deliveries again, too) would refuse a delivery whose channel is gone,
-- which a store from before 054 may hold (TestOrphansFromBeforeForeignKeysAreKept).
-- With enforcement off the deliveries are not touched at all: they reference
-- the table by name, and the renamed table is the one they point at, as in
-- 0048. Nothing else references notification_channels.
CREATE TABLE notification_channels_new (
  id          TEXT PRIMARY KEY,                 -- "nch_" + 12 random hex
  kind        TEXT NOT NULL CHECK (kind IN ('webhook', 'slack', 'discord', 'ntfy', 'email', 'telegram', 'teams', 'mattermost', 'gotify', 'pushover')),
  name        TEXT NOT NULL,
  address     TEXT NOT NULL,                    -- what the console shows (masked for the kinds whose URL or key is secret)
  events      TEXT NOT NULL,                    -- JSON ["problems","deploy_failed","deploy_succeeded"]
  paused      INTEGER NOT NULL DEFAULT 0,
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  settings    TEXT NOT NULL DEFAULT '{}'        -- JSON of the kind's non-secret settings (email, telegram, gotify, pushover)
) STRICT;
INSERT INTO notification_channels_new (id, kind, name, address, events, paused, created_at, updated_at, settings)
  SELECT id, kind, name, address, events, paused, created_at, updated_at, settings FROM notification_channels;

DROP TABLE notification_channels;
ALTER TABLE notification_channels_new RENAME TO notification_channels;
