# Security Review Report
**Story ID:** DISK-HEALTH-001
**Reviewer:** Security Researcher Agent
**Date:** 2026-12-24
**Verdict:** APPROVED WITH CONDITIONS

Inputs:
- `docs/requirements/DISK-HEALTH-001-frd.md` (DRAFT revision 1, branch `feat/disk-health-001`)
- `docs/architecture/DISK-HEALTH-001-add.md` (DRAFT revision 1, branch `feat/disk-health-001`)
- Code on `feat/disk-health-001`:
  - `internal/server/events/generator.go` (`CheckDiskSmartAlerts`, `createEvent`, `createEventAndNotify`,
    `findMatchingRule`, `evaluateMetric`, `onCooldown`, `pruneStaleEntries`, `CheckTelemetryThresholds`)
  - `internal/server/events/templates.go` (the existing `disk_smart_failing` template)
  - `internal/server/server.go` (`seedDefaultAlertRules`)
  - `internal/agent/collectors/hardware.go` (`enrichDrivesSMART`, smartctl invocation)
  - `internal/server/router.go` (the shared `/api/v1/devices/{id}` group, `adminAuth`, `deviceAuth`, ingest limiter)
  - `internal/server/handlers/device_probes.go`, `internal/server/db/device_probe_repo.go` (sub-resource pattern)
  - `internal/server/handlers/ingest_clamp.go`, `internal/server/handlers/handlers.go` (`Telemetry`, stale-snapshot
    gate, `DeleteDevice`), `internal/server/ingest/limits.go`
  - `internal/models/telemetry.go` (`DiskDrive`), `internal/models/command_policy.go` (`SanitizeText`,
    `TruncateHead`)
  - `internal/server/notify/dispatcher.go`, `ntfy.go`, `slack.go`, `discord.go`, `telegram.go`
  - `web/src/pages/settings/AlertRuleSettings.tsx` (create-from-template sets `template_id`)
  - `cmd/riot-server/migrations/` (latest is 000037; `notification_log.alert_rule_id` is `ON DELETE SET NULL`)

No code, FRD or ADD was modified. No production system was queried.

---

## Threat Model Summary

### Assets
- **The drive-failure alert path itself.** The point of the story is that a failing or dead drive reaches Ryan's
  phone. Anything that silences it (a failed registry write, a broken transaction) or drowns it (a notification flood)
  defeats the feature.
- **Physical drive identity in alert text.** The serial and operator label are what Ryan uses to pick which drive to
  pull. A wrong or unreadable name can cost a healthy drive and, with single parity, an array.
- **Server resources shared across the fleet:** the `disk_drive_registry` table, the `events` table, the in-memory
  cooldown map, the synchronous telemetry handler, and the outbound notification channels (ntfy, Slack, Discord,
  Telegram, SMTP, webhook).
- **Operator configuration:** drive labels and alert rules (including rules Ryan created before this story).

### Threat Actors
- **Compromised or buggy agent holding a valid device key.** Sends arbitrary `disk_drives` content: any serial, model,
  name, removable flag, and SMART counters, up to 25 MiB per snapshot, roughly every 15 s. It can only write its own
  device's registry rows (rows are keyed by the authenticated `device_id`), but it can consume shared resources and
  push text to Ryan's phone. Buggy drive firmware is the non-malicious version of this actor: odd bytes in serials,
  duplicate serials behind USB bridges, nonsense counters.
- **Unauthenticated LAN client.** Can reach the new routes; must get 401.
- **Authenticated admin (single role).** Sets labels and forgets drives. Not a meaningful attacker against itself, but
  its mistakes (wrong device in the URL) must not act on another device's rows.
- **Operator running a rollback.** Runs the down migration; must not lose configuration that predates the story.

### Attack Surface Introduced
- New agent-supplied fields consumed by the server: `serial`, `model`, `name`, `removable`, and the three bad-sector
  counters (one new: `smart_offline_uncorrectable`).
- A new table that grows on agent input (`disk_drive_registry`), read and written on every snapshot.
- Three new notification paths (`disk_smart_health`, `disk_bad_sectors`, `disk_missing`) carrying agent strings into
  push notifications.
- Three admin routes: `GET /api/v1/devices/{id}/disk-drives`, `PUT` and `DELETE .../disk-drives/{did}`.
- A migration that inserts default rules and a down migration that deletes rules.

---

## Findings

There are no CRITICAL findings. There is one HIGH finding, resolvable with ADD changes that do not alter the design.

### HIGH

#### SEC-001: Unbounded registry growth turns into an unbounded stream of critical notifications
**Severity:** HIGH
**Domain:** Resource exhaustion / Notification abuse
**Location:** FRD FR-003, FR-006, FR-014, FR-015; ADD AD-002, AD-003, AD-005, §3 steps 3–6
**Description:**
FR-006 caps drives *per snapshot* at 64, but nothing caps drives *per device*. Every new non-empty, non-removable
serial is registered (FR-003), and every registered drive that stops appearing becomes a `disk_missing` finding after
5 minutes (FR-015), with a cooldown key that includes the serial (AD-003). Rows are only removed by an operator Forget
or by deleting the device. So the number of rows, and the number of critical notifications per cooldown period, both
grow without bound on agent input.

The cost lands on shared resources:
- `ListByDevice` reads every row on every snapshot (§3 step 3), so evaluation cost grows with the table.
- `Dispatcher.Dispatch` is synchronous and runs inside the telemetry request (`handlers.go` calls
  `CheckTelemetryThresholds` inline). Each finding costs one HTTP call per enabled channel plus a
  `notification_log` insert, so hundreds of findings stall ingestion for that device and hammer every channel.
- The in-memory `lastSent` map gains one key per serial.

**Attack Scenario:**
1. An agent on any host is compromised (or a bug makes it emit a fresh random serial each run).
2. Each snapshot (about every 15 s, allowed by the ingest limiter) carries 64 drives with new random serials and
   `removable: false`.
3. After one hour: about 15,000 registry rows. Each serial seen once is absent from the next snapshot, so all are
   marked missing and each produces a critical `disk_missing` event and notification once its 5-minute grace passes.
4. Ryan's phone receives thousands of critical ntfy pushes per hour. Ryan mutes ntfy or disables the Disk Missing
   rule. A real drive failure on vermont then goes unnoticed, which is the exact outcome this story exists to prevent.
   The table keeps growing until someone notices.

**Required Resolution (ADD):**
1. A per-device cap on registry rows (a named constant in AD-005; something like 2x the per-snapshot cap is plenty for
   any real host). At the cap, new serials are **not registered**. Existing rows are **never evicted** to make room,
   because evicting the oldest or missing rows would let an attacker erase the signal for a real dead drive and its
   label. Hitting the cap produces one debounced warning (log, or an info event) per device, not one per snapshot.
2. A bound on drive-health notifications per device per evaluation. Above a small threshold, missing-drive findings
   for one device are collapsed into a single notification ("N drives missing on host: ..."), and the message is
   length-capped. The architect chooses the mechanism; the property is that one snapshot cannot cause more than a
   small constant number of dispatches.
3. Tests: cap reached → no new rows, existing rows untouched, one warning; 100 simultaneous missing drives → bounded
   number of dispatches.

**Blocks:** Implementation (ADD change required; small)

---

### MEDIUM

#### SEC-002: Cooldowns longer than one hour do not hold, so "Disk Missing" re-notifies about hourly, not daily
**Severity:** MEDIUM
**Domain:** Notification abuse / Business logic
**Location:** `generator.go` `pruneStaleEntries` (runs every 10 min, deletes every `lastSent` key older than 1 h);
FRD FR-015, FR-021 (Disk Missing cooldown 86400 s); ADD AD-003 (internal 24 h cooldown without a rule)
**Description:**
The comment on `pruneStaleEntries` says one hour is "well beyond any cooldown period". That is false: the seeded
"Updates Available" and "Reboot Required" rules already use 86400 s, and this story adds a third. After at most 70
minutes the key is pruned and `onCooldown` returns false, so a 24-hour cooldown acts as a 1-hour one. Cooldown state is
also lost on every server restart. This is a systemic bug that the story inherits and makes worse: a dead drive stays
missing for days while Ryan waits for a replacement, so it would page Ryan with a critical alert about 20 times a day
instead of once.
**Attack Scenario:**
No attacker needed. A drive dies on Friday and the replacement arrives Tuesday: about 100 critical pushes. A
compromised agent can do the same by dropping one serial from its snapshots. In either case, alert fatigue leads Ryan
to mute the rule.
**Required Resolution (ADD):**
- The repeat cadence for `disk_missing` must honour the rule's cooldown for the whole period. That means either cooldown
  state that keeps each key for at least its own cooldown, or a durable "last notified" time on the registry row (for
  example, `missing_alerted` becomes a timestamp) that survives pruning and restarts. The architect chooses.
- Fix or correct the `pruneStaleEntries` assumption, since it affects the existing 86400 s rules as well.
- Test: missing drive with a 24 h cooldown and the cleanup pass running → one notification in 24 h.

#### SEC-003: The sanitising spec can let one odd serial disable drive monitoring for the whole device
**Severity:** MEDIUM
**Domain:** Input validation / Availability of the alert path
**Location:** ADD AD-005 ("truncated (rune-safe) and stripped of control characters"), AD-002 `UNIQUE (device_id,
serial)`, §3 step 5 ("upserts ... in one transaction")
**Description:**
The registry write is one transaction per snapshot. Any statement error rolls it back, so the device gets no
registration, no bad-sector baseline, and no missing-drive state, on every snapshot, for as long as the bad input
lasts. There are two ways the current spec allows that:
1. **Encoding.** AD-005 says to strip "control characters" but does not require `models.SanitizeText` (NUL removal and
   invalid-UTF-8 repair) first. A NUL byte or invalid UTF-8 in a serial makes the Postgres TEXT insert fail. Drive
   firmware does produce garbage serials.
2. **Duplicates within one snapshot.** If the batched write is a multi-row `INSERT ... ON CONFLICT DO UPDATE`, two
   input rows with the same key make Postgres fail the whole statement ("cannot affect row a second time"). ADD §6
   already expects shared serials (USB-SATA bridges), and truncating to 128 characters can also make two serials
   collide.

Separately, "control characters" is ambiguous. If it means only C0/C1 (Unicode Cc), bidi overrides (U+202E),
zero-width characters (Cf) and line/paragraph separators (U+2028/2029) still pass into the dashboard and push text.
There they can reorder or hide part of the serial Ryan reads when choosing which drive to pull.
**Attack Scenario:**
A replacement drive behind a USB bridge or a quirky HBA reports a serial containing `0x00`, or two bays report the same
bridge serial. Every snapshot's `Apply` fails and only an error is logged. Weeks later a drive on that host dies and no
`disk_missing` alert fires, because the drive was never registered. A compromised agent can cause the same thing on
purpose, though it could also simply stop reporting.
**Required Resolution (ADD):**
- AD-005 specifies the order: `SanitizeText` first, then remove Unicode Cc, Cf, Zl and Zp runes, then trim, then
  truncate rune-safe to the cap. Registry keying, eligibility (empty after sanitising means ineligible), messages and
  storage all use the sanitised value.
- `Evaluate` de-duplicates eligible drives by sanitised serial before building writes (first occurrence wins), so the
  write batch never has two entries with the same key.
- A failed `Apply` must not silently disable monitoring forever. At minimum it logs at error level with the device ID,
  debounced. The SMART FAILED snapshot path stays independent of it, as §3 already specifies.
- Tests: NUL and invalid UTF-8 serial; two drives with one serial in one snapshot; serial with U+202E.

#### SEC-004: Down migration deletes alert rules that predate the story
**Severity:** MEDIUM
**Domain:** Migration safety / Data integrity
**Location:** ADD AD-004 (down migration deletes rows matching the three template IDs and metrics); FRD NFR-004
**Description:**
The template `disk_smart_failing` (metric `disk_smart_health`) already exists in `templates.go`, and
`AlertRuleSettings.tsx` sets `template_id: tpl.id` when Ryan creates a rule from a template. So an install can already
have a Ryan-created rule with `template_id = 'disk_smart_failing'` and `metric = 'disk_smart_health'`. When it does,
the up migration correctly inserts nothing (`WHERE NOT EXISTS ... metric`). The down migration then deletes Ryan's rule
anyway, because its filter matches. The same happens to any rule Ryan creates from the new `disk_bad_sectors` and
`disk_missing` templates after the upgrade. The FRD's own requirement, "removes only the rules it inserted", is not met
by matching on template ID and metric.
**Attack Scenario:**
No attacker needed. Ryan scopes a "Disk SMART Failing" rule to vermont, with a custom severity, before the upgrade.
The feature misbehaves, Ryan rolls back, and the down migration silently deletes that hand-made rule. After a later
re-upgrade the default unscoped rule comes back instead.
**Required Resolution (ADD):**
The down migration must delete only rows that this migration's up step inserted. It must be able to tell those apart
from rows that look the same (same template ID and metric) but were created by Ryan before or after the migration. The
architect chooses the marker. Add a test for AC-013: a rule created from the template before the up step survives the
down step.

---

### LOW / INFORMATIONAL

#### SEC-005: Bad-sector counters are not range-checked
**Severity:** LOW
**Domain:** Input validation / Business logic
**Location:** FRD FR-010, FR-012, FR-013; ADD AD-001
**Description:** The counters are agent-supplied `*int64`. Negative values, or values near `MaxInt64`, make
reallocated + pending + uncorrectable overflow and wrap. That leads to a bogus "increase" (a spurious warning with a
huge value) or a "decrease" that resets the baseline and hides real growth. The impact stays within the agent's own
device.
**Attack Scenario:** Sending `smart_reallocated = 9223372036854775807` and then `1` makes the total wrap negative and
then jump by about 9.2e18. The result is a warning notification with a nonsense value, which can be repeated every
cooldown.
**Required Resolution (ADD):** Negative counters are treated as absent. Each counter is clamped to a sane maximum. The
sum and the increase are computed without overflow. Add a test.

#### SEC-006: A truncated snapshot can mark real drives missing
**Severity:** LOW
**Domain:** Business logic
**Location:** FRD FR-006, FR-014; ADD §3 step 4 (`drives[:min(len,64)]` before eligibility filtering)
**Description:** Truncation happens before removable and empty-serial entries are filtered out. On a host whose list
exceeds 64 entries, registered drives past position 64 look absent and raise critical `disk_missing` alerts. The order
follows kernel names, which change between boots, so which drives get cut also changes.
**Attack Scenario:** A host has 60 real drives plus more than 4 removable or virtual entries listed ahead of some real
ones. The real drives past the cut point get false critical alerts after 5 minutes. A false "missing" alert is exactly
the case where Ryan might pull hardware.
**Required Resolution (ADD):** When the incoming list exceeds the cap, the snapshot is treated as incomplete for missing
detection, the same as FR-016's empty-list guard. Registration and SMART evaluation may still use the first N entries.

#### SEC-007: New routes and object scoping (QA verification conditions)
**Severity:** LOW
**Domain:** Authentication / Authorization / Input validation
**Location:** ADD AD-009; FRD FR-019, FR-027 to FR-029; `router.go` shared `/api/v1/devices/{id}` group
**Description:** The ADD's design is right: admin auth, rows addressed by numeric `id`, an owner check. Four gaps
remain:
- The shared device group has **no group-level auth**. Each route must carry `r.With(adminAuth)` individually (see the
  GROWTH-001 / SEC-032 comment in `router.go`). If one is forgotten, an unauthenticated LAN client can relabel or
  forget drives, which corrupts the identity Ryan uses to pull a drive.
- "Handlers check the row belongs to `{id}`" reads like GetByID followed by a separate write. The existing pattern this
  story copies is broken here: `DeviceProbeRepo.Delete` is `DELETE ... WHERE id=$1` with no device scope, so
  `DELETE /devices/A/device-probes/{pid}` deletes a probe belonging to device B. Flagged as a systemic issue.
- FRD FR-027 and FR-028 still say `{serial}` in the path; ADD AD-009 says `{did}`.
- The PUT body has no size bound, and the label rule leaves open whether "64 characters" counts runes or bytes, what
  "printable" means, and what a JSON `null` does.

**Attack Scenario:** A route added without `adminAuth` would let any LAN host `PUT` the label "parity" onto a data
drive. Separately, an admin acting on the wrong device URL could forget another device's drive.
**Required Resolution (ADD; QA verifies):**
- Each of the three routes is attached with `adminAuth`. Router tests: no session gives 401; a valid device key without
  a session gives 401.
- `SetLabel` and `Delete` take `(deviceID, id)` and enforce both in the same SQL statement. Zero rows affected gives 404.
  Test: row of device B addressed through device A gives 404 and the row is unchanged.
- The FRD is aligned to `{did}`.
- The PUT body is bounded (a few KiB) with `MaxBytesReader`. The label rule is: trim, then at most 64 runes, every rune
  `unicode.IsPrint` (which excludes Cf, so no bidi or zero-width characters). An empty string clears the label;
  `null` or a missing field gives 400.
- The registry `Apply` path never writes the `label` column (a snapshot must not clobber an operator edit).
- Frontend renders label, serial and model as text only (no `dangerouslySetInnerHTML`). A static guard or test confirms
  it.

#### SEC-008: Agent-controlled text in push notifications
**Severity:** INFORMATIONAL
**Domain:** Data exposure / Content injection
**Location:** `notify/ntfy.go`, `slack.go`, `discord.go`
**Description:** Serial (128) and model (128) are free text inside the notification body. ntfy clients turn URLs into
links. Slack attachment fields and Discord embeds send the text without escaping. A compromised agent could put a
link or a mention token in a "serial". This class already exists for hostnames, container names and mount points, so
it is not new to the story. It is noted because drive alerts are critical-priority pushes that Ryan is trained to act
on.
**Required Resolution:** None for this story. Possible follow-up: neutralise links and mentions in agent-sourced
substrings across all channels.

#### SEC-009: smartctl runs without a timeout
**Severity:** INFORMATIONAL
**Domain:** Availability
**Location:** `hardware.go` `enrichDrivesSMART` (`exec.Command("sudo", "-n", smartctl, ...)` with no context)
**Description:** A dying drive (this story's target case) can make smartctl block for minutes. If that stalls the
hardware collector or the snapshot, the server sees an offline device or stale data instead of a SMART failure. No
attacker is involved. Possible follow-up: run each smartctl with a bounded context timeout.

#### SEC-010: Concurrent snapshots for one device
**Severity:** INFORMATIONAL
**Domain:** Business logic (race)
**Location:** ADD §3 (load, then evaluate, then apply, not serialised per device)
**Description:** Two overlapping snapshots from one device can both see "first sight" or both see "increase", which
gives duplicate events. The in-memory cooldown limits duplicate notifications. Forget racing an in-flight `Apply`
re-creates the row without its label, which the FRD already accepts. Acceptable as is.

---

## Positive Observations
- **Rows are keyed by the authenticated `device_id`.** An agent can never create, relabel or hide another device's
  drives. Cross-device spoofing is impossible by construction.
- **URLs carry numeric `id`, not serials** (AD-002). This removes path-encoding and traversal concerns for odd serials.
- **Pure decision core with `now` injected** (AD-001). Every edge case is unit-testable without a DB, and the
  sanitising and capping conditions above become cheap to test.
- **Silent first-sight baseline** (FR-011) and the **empty-list guard plus 5-minute grace** (FR-016, AD-007) prevent a
  deploy-time storm and one-snapshot glitches.
- **Stale snapshots skip alert evaluation** (`handlers.go` returns before `CheckTelemetryThresholds` when `stale`). A
  replayed old snapshot with fewer drives cannot mark drives missing.
- **SMART FAILED still fires when the registry is unavailable** (§3, error handling). The alert path fails open.
- **Length caps on agent strings are already in the NFR** (NFR-002), and device deletion cascades to the registry
  (`ON DELETE CASCADE`, hard delete in `DeviceRepo.Delete`).
- **Gap 1 closed through the existing rule engine.** Ryan can scope, mute or re-severity drive alerts like any rule, and
  no bypass path exists.

---

## Verdict Rationale

**APPROVED WITH CONDITIONS.** No CRITICAL findings. The single HIGH (SEC-001) and the MEDIUMs have clear resolutions
that fit inside the current design: constants, sanitising order, one de-duplication step, a migration marker and a
durable cooldown. None needs a different architecture. The architect folds the conditions below into ADD revision 2.
Senior dev implements against that revision. QA verifies each condition with the tests named.

Required conditions (ADD changes):
1. **C-1 (SEC-001):** Per-device registry row cap (AD-005 constant). At the cap, refuse new serials and never evict
   existing rows. One debounced warning per device.
2. **C-2 (SEC-001):** Bound drive-health dispatches per device per evaluation. Above a small threshold, collapse
   missing-drive findings into one length-capped notification.
3. **C-3 (SEC-002):** The `disk_missing` repeat cadence honours the full rule cooldown (24 h) across the cleanup prune
   and server restarts, either through durable per-row "last notified" state or cooldown retention of at least the
   cooldown. Correct the `pruneStaleEntries` one-hour assumption.
4. **C-4 (SEC-003):** Sanitising order is `SanitizeText`, then strip Cc/Cf/Zl/Zp, trim, and rune-safe truncate.
   Everything keys and stores on the sanitised serial, and empty means ineligible. `Evaluate` de-duplicates by sanitised
   serial within a snapshot. A failed `Apply` logs at error level, debounced.
5. **C-5 (SEC-004):** The down migration removes only the rules its up step inserted, never a look-alike rule Ryan
   created before or after.
6. **C-6 (SEC-005):** Negative counters count as absent, each counter is clamped, and the sum and increase are
   overflow-safe.
7. **C-7 (SEC-006):** A snapshot over the per-snapshot cap skips missing detection.
8. **C-8 (SEC-007):** Each route carries `adminAuth`. `SetLabel` and `Delete` are scoped by `(device_id, id)` in SQL, and
   zero rows gives 404. The PUT body is bounded. The label rule is: trim, at most 64 runes, `unicode.IsPrint`, empty
   clears, `null` gives 400. `Apply` never writes `label`. FRD FR-027 and FR-028 are aligned to `{did}`. Router and
   handler tests cover 401 and cross-device 404.
