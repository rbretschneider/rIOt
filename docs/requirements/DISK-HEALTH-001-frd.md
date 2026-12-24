# Formal Requirements Document

- **Story ID:** DISK-HEALTH-001
- **Title:** Drive health alerts that reach the phone and name the physical drive
- **Author:** Clod (business developer role), from Ryan's request of 2026-12-24
- **Date:** 2026-12-24
- **Revision:** 2
- **Status:** DRAFT. Product decisions marked **(default)** were set on Ryan's behalf; Ryan reviews them in the PR.

## Changelog

- **Revision 1 (2026-12-24):** First draft.
- **Revision 2 (2026-12-24):** Security review conditions C-1 to C-8 (registry cap, notification cap, durable cooldowns, sanitising, migration down keeps rules, counter ranges, truncation guard, API by row id).

---

## 1. Executive Summary

rIOt collects SMART data from every Linux agent but its drive alerts have four gaps, found while planning drive
replacement for Ryan's home-built NAS ("vermont": 8 drives on an LSI HBA, no backplane, no locate LEDs):

1. A SMART health FAILED event is created on the dashboard but **never notified**: the hardcoded path calls
   `createEvent`, and notifications are only dispatched through a matching alert rule.
2. **No early warning.** Reallocated (attr 5) and pending (attr 197) sector counts are collected but never alerted
   on. Offline-uncorrectable sectors (attr 198) are not collected.
3. A drive that **dies outright** (drops off the bus) is not noticed: it just disappears from telemetry.
4. Alerts name drives by kernel name and model ("sdc (WDC WUH721414AL)"). Kernel names change between boots and
   several drives often share a model, so the alert cannot point at a physical drive. The serial is collected but
   unused.

This story closes all four: rule-driven notifications for SMART failure, rising bad sectors and missing drives; a
per-device registry of drives keyed by serial, with an optional operator label (for example "d3" or "parity"); and
alert text that names the drive by label, serial, model and current kernel name.

## 2. Background & Context

- Ryan's NAS has two SnapRAID parity drives and six data drives. Ryan finds a failed drive by the serial printed on
  its label. A stopgap shell watcher on the NAS covers gaps 2–4 today; once this story ships it will be retired.
- rIOt's notification model: events are always stored and broadcast; a notification goes to channels (ntfy etc.)
  only when an enabled alert rule matches the metric, device scope and threshold, outside its cooldown.
- Default rules are seeded only on a fresh install (`seedDefaultAlertRules` runs when no rules exist). Existing
  installs need a migration to get new defaults.

## 3. Actors

- **Operator (Ryan):** receives notifications, labels drives, forgets replaced drives.
- **Agent:** collects drive inventory and SMART attributes.
- **Server:** keeps the drive registry, evaluates drive alerts, dispatches notifications.

## 4. Functional Requirements

### Collection (agent)

- **FR-001** The agent collects ATA SMART attribute 198 (Offline Uncorrectable) raw value into a new optional drive
  field `smart_offline_uncorrectable`, alongside the existing reallocated (5) and pending (197) fields.
- **FR-002** The SMART throttle cache carries the new field between smartctl runs exactly like the existing fields.

### Drive registry (server)

- **FR-003** The server keeps a registry of drives per device, keyed by `(device_id, serial)`. A drive is registered
  automatically the first time a telemetry snapshot reports it with a non-empty serial and `removable` false.
- **FR-004** Each registry entry stores: serial, optional label, last model, last kernel name, first seen, last seen,
  last bad-sector total, and missing-since (null while present).
- **FR-005** Drives with an empty serial or `removable: true` are never registered (USB sticks, SD cards, virtual
  disks without serials).
- **FR-006** At most 64 drives per snapshot are processed (**default**); extra entries are ignored.
- **FR-007** Deleting a device deletes its registry entries.

### Gap 1: SMART failure notifies

- **FR-008** When a drive reports SMART health `FAILED`, the server stores a critical `disk_smart_failing` event (as
  today) and, when an enabled rule for metric `disk_smart_health` matches the device, dispatches a notification
  through that rule. Cooldown is per device, rule and drive serial.
- **FR-009** With no matching rule the event is still stored, not notified (today's behaviour).

### Gap 2: rising bad sectors

- **FR-010** A drive's bad-sector total is reallocated + pending + offline-uncorrectable (missing fields count as 0;
  NVMe media errors already map to reallocated).
- **FR-011** The first total recorded for a registry entry is a silent baseline.
- **FR-012** When a later total is higher than the recorded one, the server stores a `disk_bad_sectors` warning event
  whose message gives the old and new totals, evaluates metric `disk_bad_sectors` with value = the increase, and
  notifies through a matching rule. The recorded total is then updated.
- **FR-013** A lower total (pending sectors cleared) updates the recorded total without an event.

### Gap 3: missing drive

- **FR-014** A registered drive that is absent from a snapshot whose drive list is non-empty is marked missing
  (missing-since = now) on its first absence.
- **FR-015** When a drive has been missing for at least 5 minutes (**default**, rides out a one-snapshot sysfs
  glitch), the server stores a critical `disk_missing` event and notifies through a matching `disk_missing` rule,
  repeating no more often than the rule's cooldown.
- **FR-016** A snapshot with an empty or absent drive list never marks drives missing (collection failure, non-Linux
  agent).
- **FR-017** When a missing drive reappears, missing-since is cleared and an info `disk_returned` event is stored
  (not notified), only if a `disk_missing` event had been raised for that absence.

### Gap 4: drive identity in alerts

- **FR-018** Every drive alert message names the drive as `<label> (serial <S>, <model>, <name>)` when labelled, else
  `serial <S> (<model>, <name>)`. A missing drive uses its last known model and name.
- **FR-019** The operator can set or clear a label per registry entry: trimmed, at most 64 characters, printable
  characters only.
- **FR-020** The operator can "forget" a registry entry (after replacing a drive). A forgotten drive that is seen
  again is registered afresh.

### Rules and defaults

- **FR-021** Three default rules exist (**default** values), seeded on fresh installs and inserted by migration on
  existing installs when no rule with that metric exists yet:

  | Name | Metric | Operator / threshold | Severity | Cooldown |
  |---|---|---|---|---|
  | Disk SMART Failing | `disk_smart_health` | `== 1` | critical | 3600 s |
  | Disk Bad Sectors Rising | `disk_bad_sectors` | `> 0` | warning | 3600 s |
  | Disk Missing | `disk_missing` | `== 1` | critical | 86400 s |

  All three: enabled, notify on, no device scope.
- **FR-022** The three metrics appear in the alert-rule editor (metric list, labels, default hints), so they can be
  edited, scoped to devices, disabled or have notify turned off like any rule.

### Dashboard

- **FR-023** The device page's Disk Drives table shows each drive's label (editable inline) and serial.
- **FR-024** Registry drives not in the latest telemetry are listed with a "Missing" badge, last seen time, and a
  Forget action.
- **FR-025** Event-type labels exist for `disk_bad_sectors`, `disk_missing` and `disk_returned`.

### API

- **FR-026** `GET /api/v1/devices/{id}/disk-drives` lists the device's registry entries.
- **FR-027** `PUT /api/v1/devices/{id}/disk-drives/{did}` with `{"label": "..."}` sets the label; 400 on an
  invalid label, 404 when the row does not exist or belongs to another device.
- **FR-028** `DELETE /api/v1/devices/{id}/disk-drives/{did}` forgets the entry; 404 if unknown.
- **FR-029** These endpoints use the same dashboard authentication as other device endpoints.

## 5. Non-Functional Requirements

- **NFR-001** Registry upkeep adds at most one read and one batched write per telemetry snapshot per device.
- **NFR-002** Agent payload fields are untrusted: serial, model and name are length-capped before storage and before
  use in messages (serial 128, model 128, name 64 characters **default**).
- **NFR-003** No change to agents that predate FR-001: the server treats the new field as optional.
- **NFR-004** Migration is reversible: the down migration drops the registry table. It never deletes alert rules
  (rules for metrics that no longer fire are inert), so a down step cannot remove a rule the operator made.

## 6. Acceptance Criteria

- **AC-001** Agent parses attr 198 into `smart_offline_uncorrectable` (unit test on smartctl JSON fixture).
- **AC-002** Throttle overlay keeps `smart_offline_uncorrectable` between runs.
- **AC-003** First snapshot registers non-removable drives with serials; skips empty-serial and removable drives.
- **AC-004** SMART FAILED with a matching enabled rule → event stored and one notification dispatched; repeated
  snapshot inside cooldown → no second notification.
- **AC-005** SMART FAILED with no rule → event stored, no dispatch.
- **AC-006** Bad-sector total first seen as 3 → no event; next snapshot 5 → `disk_bad_sectors` event, dispatch with
  value 2, message contains "3" and "5"; next snapshot 4 → no event, recorded total 4.
- **AC-007** Registered drive absent once → missing-since set, no event; absent again after ≥ 5 min → `disk_missing`
  event + dispatch; message names serial and label.
- **AC-008** Empty drive list → no drive marked missing.
- **AC-009** Missing drive reappears after a `disk_missing` event → `disk_returned` info event, missing-since cleared;
  reappears before an event was raised → no event.
- **AC-010** Alert message format matches FR-018 with and without label.
- **AC-011** PUT label: valid label stored; 65-character or control-character label → 400; unknown serial → 404.
- **AC-012** DELETE forgets; the drive re-registers on the next snapshot.
- **AC-013** Migration on a DB that already has a `disk_missing` rule does not add a duplicate; on a DB without,
  adds all three; down migration drops the table and leaves every alert rule in place.
- **AC-014** Fresh-install seeding includes the three rules.
- **AC-015** Dashboard shows label (editable), serial, missing drives with Forget (frontend tests).
- **AC-016** More than 64 drives in a snapshot → only the first 64 processed.

## 7. Out of Scope

- Locate-LED control (needs a backplane / SES enclosure; vermont has none).
- Windows and macOS SMART collection changes.
- Mapping drives to RAID/SnapRAID roles automatically (the operator label covers it).
- Trend graphs of sector counts.

## 8. Open Questions / Defaults set on Ryan's behalf

1. Missing-drive grace 5 minutes, repeat cooldown 24 h.
2. Bad-sector alert fires on any increase (threshold 0); no absolute-count alert.
3. 64-drive cap per snapshot; label max 64 characters.
4. "Forget" deletes the registry row (re-registers if the drive returns) rather than keeping a tombstone.
