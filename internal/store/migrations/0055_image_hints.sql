-- Newer version hints for pinned images (the Security tab, after feature 066).
--
-- image_hints: while a service's version line is off (no versions.<service>
-- setting), the image check still looks at the registry's tags and notes the
-- newest patch and the newest minor of the tag the service names. A hint is
-- only something to tell the owner: it is never scanned and never a candidate.
-- One row per service, and none when no newer version exists.
--   tag         the stored tag the hint was found for; a row whose tag is no
--               longer the service's is stale and is not shown
--   patch       the newest tag in the tag's line of patches; '' when there is none
--   minor       the newest tag with a higher minor in the same major; '' when there is none
--   checked_at  when the registry was last read for it
CREATE TABLE image_hints (
  app_id     TEXT NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
  service    TEXT NOT NULL,
  tag        TEXT NOT NULL,
  patch      TEXT NOT NULL DEFAULT '',
  minor      TEXT NOT NULL DEFAULT '',
  checked_at TEXT NOT NULL,
  PRIMARY KEY (app_id, service)
) STRICT;
