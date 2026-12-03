-- Desired state survives node outages: status becomes node_lost, but the
-- control plane still knows the workspace was supposed to be running and can
-- start it again once the worker comes back.
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS desired_status TEXT NOT NULL DEFAULT '';

UPDATE workspaces SET desired_status = status
WHERE desired_status = '' AND status IN ('running', 'stopped', 'suspended');
