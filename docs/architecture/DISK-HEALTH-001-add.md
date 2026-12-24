# Architecture Decision Document

- **Story ID:** DISK-HEALTH-001
- **FRD:** `docs/requirements/DISK-HEALTH-001-frd.md`
- **Author:** Clod (architect role)
- **Date:** 2026-12-24
- **Revision:** 2
- **Status:** DRAFT

## Changelog

- **Revision 1 (2026-12-24):** First draft.
- **Revision 2 (2026-12-24):** Adopts security review conditions C-1 to C-8
  (`docs/security/DISK-HEALTH-001-security-review.md`). See §7, which **supersedes** any conflicting text above it.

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

## 7. Revision 2: security conditions (supersedes §1–§6 where they conflict)

- **AD-012 (C-1) Registry cap.** `MaxRegistryEntriesPerDevice = 128`. At the cap, `Evaluate` does not register new
  serials and never evicts existing rows. It reports `plan.CapReached = true`; the generator logs one warning per
  device per hour (in-memory debounce, key `"<device>:disk_registry_cap"`).
- **AD-013 (C-2) Notification cap.** `MaxDriveNotificationsPerSnapshot = 5`. The generator sends at most 5 drive
  notifications per device per evaluation. Missing-drive findings beyond what fits are folded into **one** combined
  `disk_missing` event and notification: "N drives missing on <host>: <label1>; <label2>; …", message capped at
  `MaxCombinedMessageLen = 1000` runes. Events for SMART and bad-sector findings beyond the cap are still stored, not
  notified.
- **AD-014 (C-3) Durable cooldowns.** The registry gains `missing_notified_at TIMESTAMPTZ` and
  `smart_notified_at TIMESTAMPTZ`. For `disk_missing` and `disk_smart_health` the cooldown is decided from these
  columns (rule cooldown when a rule matches, else the defaults in AD-003), so it survives restarts and the in-memory
  prune; the plan writes the new timestamp when a notification-bearing event is emitted. Bad-sector findings are
  growth-triggered, so the in-memory cooldown is enough for them. Separately, `pruneStaleEntries` keeps entries for
  `cooldownRetention = 7 * 24 * time.Hour` instead of one hour, which also fixes the existing 86400 s rules
  ("Updates Available", "Reboot Required") whose cooldown the prune was silently cutting to about an hour.
- **AD-015 (C-4) Sanitising order.** For serial, model and name: `models.SanitizeText` → drop runes in Unicode
  categories Cc, Cf, Zl, Zp → `strings.TrimSpace` → rune-safe truncate to the AD-005 length. The registry keys and
  stores the cleaned serial; an empty cleaned serial is ineligible. `Evaluate` keeps only the first drive per cleaned
  serial in a snapshot (so a batched upsert never sees a duplicate key). A failed `Apply` is logged at error level,
  debounced to once per device per hour.
- **AD-016 (C-5) Migration down.** The down migration only drops the registry table. It does not delete alert rules
  (FRD NFR-004 rev 2). The up migration's `WHERE NOT EXISTS (... metric = ...)` guard stays.
- **AD-017 (C-6) Counter ranges.** Each of reallocated, pending and offline-uncorrectable: negative → treated as
  absent (0); clamped to `MaxSectorCounter = 1_000_000_000`. Sum and increase are computed in int64 after clamping,
  so they cannot overflow.
- **AD-018 (C-7) Truncation guard.** If the raw snapshot drive list is longer than `MaxDrivesPerSnapshot`, `Evaluate`
  processes the first 64 for registration and health, but marks **nothing** missing for that snapshot.
- **AD-019 (C-8) API hardening.**
  - Each of the three routes carries `r.With(adminAuth)` explicitly.
  - Repository `SetLabel(ctx, deviceID, id, label)` and `Delete(ctx, deviceID, id)` use
    `WHERE device_id = $1 AND id = $2`; zero rows affected → `db.ErrNotFound` → 404.
  - PUT body bounded with `http.MaxBytesReader` (4 KiB). Body `{"label": string}`; a missing or `null` label → 400;
    empty string clears the label. `ValidateLabel`: trim, ≤ 64 runes, every rune `unicode.IsPrint`.
  - The telemetry write path (`Apply`) never writes `label`.
  - Handler tests: 401 without a session, 401 with only a device key, 404 when device B's row is addressed through
    device A's URL.
  - The pre-existing `DeviceProbeRepo.Delete` (`WHERE id = $1` only) has the same flaw; it is **out of scope** here
    and recorded as a follow-up.

Registry columns after revision 2: `id, device_id, serial, label, model, last_name, bad_sectors, first_seen_at,
last_seen_at, missing_since, missing_alerted, missing_notified_at, smart_notified_at`.
