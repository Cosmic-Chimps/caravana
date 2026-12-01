-- Task 42f9: why a domain has no certificate, and ordering it again.
--
-- domain_checks gains what Caravana read from Traefik's log and what it did
-- about it. Every column is NULL until something is known, and none holds text
-- the CA wrote: only a problem type (letters), its HTTP status, the address a
-- connection problem named and the times.
--   acme_error_type, _status, _address, _retry_after, _at
--       the newest failed order read from Traefik's log for the host
--   ordered_at, ordered_by
--       when a new order was asked for (a change of Traefik's dynamic
--       configuration), by the owner or by Caravana
--   dns_here_since
--       since when the host's DNS has pointed here, as the checks saw it
ALTER TABLE domain_checks ADD COLUMN acme_error_type TEXT;
ALTER TABLE domain_checks ADD COLUMN acme_error_status INTEGER;
ALTER TABLE domain_checks ADD COLUMN acme_error_address TEXT;
ALTER TABLE domain_checks ADD COLUMN acme_error_retry_after TEXT;
ALTER TABLE domain_checks ADD COLUMN acme_error_at TEXT;
ALTER TABLE domain_checks ADD COLUMN ordered_at TEXT;
ALTER TABLE domain_checks ADD COLUMN ordered_by TEXT CHECK (ordered_by IN ('owner', 'caravana'));
ALTER TABLE domain_checks ADD COLUMN dns_here_since TEXT;
