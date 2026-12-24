-- Drops the registry only. Alert rules are never deleted here: a rule the
-- operator made or edited must survive a down step (DISK-HEALTH-001 NFR-004).
DROP TABLE IF EXISTS disk_drive_registry;
