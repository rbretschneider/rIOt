# Architecture Decision Document

- **Story ID:** DISK-HEALTH-001
- **FRD:** `docs/requirements/DISK-HEALTH-001-frd.md`
- **Author:** Clod (architect role)
- **Date:** 2026-12-24
- **Revision:** 1
- **Status:** DRAFT

## Changelog

- **Revision 1 (2026-12-24):** First draft.

---

## 1. Summary

A new domain package, `internal/server/diskhealth`, holds all drive-health decisions as **pure functions** over
(snapshot drives, registry entries, now). It returns a `Plan`: registry writes plus findings. The events
`Generator` gets the registry repository injected (setter, like `SetExpectedActivity`), loads the device's
registry once per snapshot, asks `diskhealth` for the plan, persists the registry writes in one transaction, and
turns findings into events and rule-driven notifications through the existing `createEventAndNotify` path. The
hardcoded SMART-FAILED block in `CheckDiskSmartAlerts` is replaced by this flow; the temperature rule path is
unchanged except for the drive label.

## 2. Decisions

- **AD-001 Pure domain core.** `diskhealth.Evaluate(in EvaluateInput) Plan` has no I/O and no clock of its own
  (`now` is an input). All FRD behaviour for registration, baseline, growth, missing, return and labels lives here
  and is unit-tested without a database.
- **AD-002 Registry table** `disk_drive_registry`:

  ```sql
  CREATE TABLE disk_drive_registry (
      id               BIGSERIAL PRIMARY KEY,
      device_id        TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
      serial           TEXT NOT NULL,
      label            TEXT NOT NULL DEFAULT '',
      model            TEXT NOT NULL DEFAULT '',
      last_name        TEXT NOT NULL DEFAULT '',
      bad_sectors      BIGINT,              -- NULL until the first SMART reading (baseline)
      first_seen_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
      last_seen_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
      missing_since    TIMESTAMPTZ,
      missing_alerted  BOOLEAN NOT NULL DEFAULT false,
      UNIQUE (device_id, serial)
  );
  ```

  `missing_alerted` records whether a `disk_missing` event was raised for the current absence (FR-017). The API
  addresses rows by `id`, not by serial, so serials with odd characters never reach a URL path.
- **AD-003 Rule-driven notification for every drive finding.** Findings map to metric + event type:

  | Finding | Metric | Value | Event type | Severity without rule |
  |---|---|---|---|---|
  | SMART FAILED | `disk_smart_health` | 1 | `disk_smart_failing` (existing) | critical |
  | Bad sectors rose | `disk_bad_sectors` | increase | `disk_bad_sectors` (new) | warning |
  | Missing ≥ grace | `disk_missing` | 1 | `disk_missing` (new) | critical |
  | Returned | none | – | `disk_returned` (new) | info, never notified |

  The generator resolves the rule with `findMatchingRule(metric, device, hostname, value)`. With a rule: severity =
  rule severity, cooldown key `"<device>:rule:<ruleID>:<serial>"`, rule cooldown, `createEventAndNotify`. Without:
  event stored with the default severity, internal cooldown key `"<device>:<eventType>:<serial>"` (1 h for SMART
  and sectors, 24 h for missing), `createEvent` (FR-009). Bad-sector findings are never suppressed by cooldown for
  the *registry update*: the plan always records the new total; only the event/notification is cooled down.
- **AD-004 Default rules.** `seedDefaultAlertRules` gains the three FRD rules with template IDs
  `disk_smart_failing`, `disk_bad_sectors`, `disk_missing`. Migration `000038_disk_drive_registry` inserts each with
  `INSERT ... SELECT ... WHERE NOT EXISTS (SELECT 1 FROM alert_rules WHERE metric = '<metric>')`; the down migration
  deletes rows with those template IDs **and** those metrics, then drops the table.
- **AD-005 Constants** in `diskhealth`: `MaxDrivesPerSnapshot = 64`, `MissingGrace = 5 * time.Minute`,
  `MaxSerialLen = 128`, `MaxModelLen = 128`, `MaxNameLen = 64`, `MaxLabelLen = 64`. Agent strings are truncated
  (rune-safe) and stripped of control characters before storage or message use (NFR-002).
- **AD-006 Label format** lives in one function, `diskhealth.DriveLabel(entry)` (FR-018), used by every drive
  message including the temperature message (which falls back to today's `name (model)` when the drive has no
  serial).
- **AD-007 Missing detection guard.** `Evaluate` marks nothing missing when the snapshot's eligible drive list is
  empty (FR-016). Eligible = non-empty serial (after sanitising) and not removable (FR-005).
- **AD-008 Agent.** `models.DiskDrive` gains `SmartOfflineUncorrectable *int64 \`json:"smart_offline_uncorrectable,omitempty"\``.
  `enrichDrivesSMART` maps ATA attribute 198; `collectDiskDrivesThrottled` overlays it. Old agents simply omit it.
- **AD-009 API** (admin auth, in the existing `/api/v1/devices/{id}` route group in `router.go`):
  `GET /disk-drives`, `PUT /disk-drives/{did}` (`{"label": string}`), `DELETE /disk-drives/{did}`. Handlers check
  the row belongs to `{id}` (404 otherwise). Label validation is `diskhealth.ValidateLabel` (shared with tests).
- **AD-010 Frontend.** `DeviceDetail.tsx` Disk Drives section fetches `/disk-drives`, merges by serial with
  telemetry, adds Label (inline edit, save on Enter/blur) and Serial columns, and renders registry-only rows as
  Missing with last-seen time and a Forget button (confirm dialog). Metric lists in `CreateAlertDialog.tsx`,
  `AlertRuleSettings.tsx`, and event labels in `components/ui/labels.ts` gain the new metrics/event types. API
  client functions and `DiskDriveRegistryEntry` type go where existing device API calls and types live.
- **AD-011 Templates.** `events/templates.go`: update `disk_smart_failing` description (rule-driven, not "no rule
  required") and add `disk_bad_sectors` and `disk_missing` templates.

## 3. Data flow (per telemetry snapshot)

1. `CheckTelemetryThresholds` → `CheckDiskSmartAlerts(ctx, deviceID, hostname, drives)` (signature unchanged).
2. If no registry repo is injected (tests, old wiring): behave as today but use `createEventAndNotify` for SMART
   FAILED via a `disk_smart_health` rule (gap 1 still closed).
3. `entries := registry.ListByDevice(ctx, deviceID)`.
4. `plan := diskhealth.Evaluate({Drives: drives[:min(len,64)], Entries: entries, Now: g.now()})`.
5. `registry.Apply(ctx, deviceID, plan.Writes)` in one transaction (upserts for seen drives, missing_since /
   missing_alerted / bad_sectors updates).
6. For each `plan.Findings`: emit as in AD-003. A missing finding is only produced when `now - missing_since >=
   MissingGrace`; the generator's cooldown governs repeats; `plan.Writes` sets `missing_alerted = true` with it.
7. Temperature: unchanged rule evaluation, message uses `DriveLabel`.

Errors from the registry repo are logged and the step returns (no partial alerting on a failed load); the SMART
FAILED event is still emitted from the snapshot alone so a DB hiccup never hides a failing drive.

## 4. Component changes

| File | Change |
|---|---|
| `cmd/riot-server/migrations/000038_disk_drive_registry.{up,down}.sql` | New table + default rules (AD-002, AD-004) |
| `internal/models/telemetry.go` | `SmartOfflineUncorrectable` field |
| `internal/models/disk_registry.go` | New: `DiskDriveRegistryEntry` |
| `internal/models/events.go` | `EventDiskBadSectors`, `EventDiskMissing`, `EventDiskReturned` |
| `internal/agent/collectors/hardware.go` | attr 198 + overlay (AD-008) |
| `internal/server/diskhealth/` | New package: `evaluate.go`, `plan.go`, `label.go`, `sanitize.go`, `constants.go` + tests |
| `internal/server/db/interfaces.go` | `DiskRegistryRepository` (ListByDevice, Apply, GetByID, SetLabel, Delete) |
| `internal/server/db/disk_registry_repo.go` | pgx implementation (+ `_pg_test.go` following existing pg test helper) |
| `internal/server/events/generator.go` | `SetDiskRegistry`, rewritten `CheckDiskSmartAlerts` (AD-003, §3) |
| `internal/server/events/templates.go` | AD-011 |
| `internal/server/server.go` | wire repo + setter; seed defaults (AD-004) |
| `internal/server/handlers/disk_drives.go` | New handlers (AD-009) |
| `internal/server/router.go` | three routes |
| `web/src/...` | AD-010 |
| `docs/` | user-facing alert docs (technical writer) |

## 5. Testing

- `diskhealth`: table tests for AC-003, 006–010, 016 and sanitising.
- `events`: generator tests with fake registry repo + fake dispatcher for AC-004, 005, 007 (notify path), 009.
- `db`: pg tests for Apply/ListByDevice/SetLabel/Delete and cascade (skipped without a test DB, per existing
  helper); migration up/down idempotence for AC-013.
- `handlers`: AC-011, 012.
- `collectors`: AC-001, 002 with a smartctl JSON fixture containing attrs 5, 197, 198.
- Frontend: vitest for AC-015.

## 6. Risks

- **Alert storm on first deploy:** none: first sight is a silent baseline, and missing requires prior registration.
- **Agent collection glitch** marking drives missing: guarded by FR-016 and the 5-minute grace.
- **Hosts that rename serials** (some USB-SATA bridges report the bridge serial): such drives are `removable` or
  share a serial; a shared serial collapses into one entry, which is acceptable (documented).
