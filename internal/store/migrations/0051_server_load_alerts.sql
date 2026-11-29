-- Server load alerts: when a server's CPU or memory stays at or above a percent for 10 minutes, it is
-- an item on the needs-you list (server_cpu_high, server_memory_high).
--
-- server_load_settings is the owner's one row: the two thresholds, in percent of what the server has.
-- An installation that never changes them has 90. Nothing else is stored: the items are derived from
-- the host samples (metrics_host) on every read, like the disk item.

CREATE TABLE server_load_settings (
  id              INTEGER PRIMARY KEY CHECK (id = 1),
  cpu_percent     INTEGER NOT NULL DEFAULT 90 CHECK (cpu_percent BETWEEN 50 AND 99),
  memory_percent  INTEGER NOT NULL DEFAULT 90 CHECK (memory_percent BETWEEN 50 AND 99)
) STRICT;
INSERT INTO server_load_settings (id) VALUES (1);
