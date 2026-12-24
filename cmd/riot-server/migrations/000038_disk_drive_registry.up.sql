-- DISK-HEALTH-001: per-device registry of physical drives keyed by serial, plus
-- default alert rules for SMART failure, rising bad sectors and missing drives.
CREATE TABLE IF NOT EXISTS disk_drive_registry (
    id                  BIGSERIAL PRIMARY KEY,
    device_id           TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    serial              TEXT NOT NULL,
    label               TEXT NOT NULL DEFAULT '',
    model               TEXT NOT NULL DEFAULT '',
    last_name           TEXT NOT NULL DEFAULT '',
    bad_sectors         BIGINT,
    first_seen_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    missing_since       TIMESTAMPTZ,
    missing_alerted     BOOLEAN NOT NULL DEFAULT false,
    missing_notified_at TIMESTAMPTZ,
    smart_notified_at   TIMESTAMPTZ,
    UNIQUE (device_id, serial)
);

-- Default rules for existing installs. A fresh install has no rules yet: the
-- server seeds every default itself on first start, so the EXISTS guard keeps
-- this migration from making the table non-empty and suppressing that seed.
-- The NOT EXISTS guard never adds a second rule for a metric the operator
-- already has.
INSERT INTO alert_rules (name, enabled, metric, operator, threshold, severity, cooldown_seconds, notify, template_id)
SELECT 'Disk SMART Failing', true, 'disk_smart_health', '==', 1, 'critical', 3600, true, 'disk_smart_failing'
WHERE EXISTS (SELECT 1 FROM alert_rules)
  AND NOT EXISTS (SELECT 1 FROM alert_rules WHERE metric = 'disk_smart_health');

INSERT INTO alert_rules (name, enabled, metric, operator, threshold, severity, cooldown_seconds, notify, template_id)
SELECT 'Disk Bad Sectors Rising', true, 'disk_bad_sectors', '>', 0, 'warning', 3600, true, 'disk_bad_sectors'
WHERE EXISTS (SELECT 1 FROM alert_rules)
  AND NOT EXISTS (SELECT 1 FROM alert_rules WHERE metric = 'disk_bad_sectors');

INSERT INTO alert_rules (name, enabled, metric, operator, threshold, severity, cooldown_seconds, notify, template_id)
SELECT 'Disk Missing', true, 'disk_missing', '==', 1, 'critical', 86400, true, 'disk_missing'
WHERE EXISTS (SELECT 1 FROM alert_rules)
  AND NOT EXISTS (SELECT 1 FROM alert_rules WHERE metric = 'disk_missing');
