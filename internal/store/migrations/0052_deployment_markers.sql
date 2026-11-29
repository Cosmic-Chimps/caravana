-- Task sg56: which services a deployment replaced.
--
-- Each task group of a Nomad job carries the ID of the deployment that last
-- changed it (a deploy leaves the groups it didn't change as they were). This
-- column holds the markers the deployment's job was registered with, as one
-- JSON object from service name to deployment ID: the services whose marker is
-- the deployment's own are the ones whose copies it replaced. NULL until Nomad
-- accepted the job, and for deployments recorded before; the console and the
-- API then say nothing of it.
ALTER TABLE deployments ADD COLUMN markers TEXT;
