# QA Report

**Story ID:** DISK-HEALTH-001
**QA Engineer:** QA Agent (Sonnet 5.5)
**Date:** 2026-12-24
**Branch:** `feat/disk-health-001` (implementation `70f1114..d5cfdee`, plus the QA test commit)
**Verdict:** PASS WITH NOTES (initial run FAIL on QA-1; fixed in 7797ee8, re-verified, see Re-test)

---

## Test Run Summary

| Run | Result |
|---|---|
| `go vet ./...` | clean |
| `go test ./... -count=1` | all packages `ok`, 0 failing |
| `DISKHEALTH001` PG-gated tests (8) against the throwaway `riot_disk_health_test_pg` (PG 16), run by QA | 8 of 8 pass (about 33 s each). The container was started and stopped again; not deleted. |
| `cd web && npx tsc --noEmit` | clean |
| `cd web && npm run test:run` | 158 files, 2753 tests pass |
| `cd web && npm run build` | built (existing chunk-size warning only) |
| QA tests added | 6 pass, 1 skipped (documents defect QA-1, fails red when the skip is removed) |

No flaky test seen. Coverage percentage not collected.

## AC Coverage Audit

| AC | Status | Tests | Gap |
|---|---|---|---|
| AC-001 | COVERED | `hardware_smart_test.go` AC001 | |
| AC-002 | COVERED | AC002 overlay test | |
| AC-003 | COVERED | `evaluate_test.go` AC003 (x2); QA control-only serial, QA duplicate serials | |
| AC-004 | COVERED | `disk_alerts_test.go` AC004 (6), incl. restart and scope | |
| AC-005 | COVERED | AC005 (no rule: stored, no dispatch, severity) | |
| AC-006 | COVERED | evaluate + events AC006; QA first snapshot with nonzero sectors | |
| AC-007 | COVERED | AC007 (grace boundary, label and serial in message, durable cooldown); QA return-then-vanish | |
| AC-008 | COVERED | AC008 (both layers) | |
| AC-009 | COVERED | AC009 (both layers) | |
| AC-010 | COVERED | AC010 message and label tests | |
| AC-011 | COVERED | handler AC011 (9 bad bodies, 64 ok, 65 rejected, 404, oversize) | |
| AC-012 | COVERED | handler + PG AC012 | |
| AC-013 | COVERED | PG AC013 (existing install, no duplicate, fresh install, down keeps rules) | Ran green here. |
| AC-014 | COVERED | `disk_health_seed_test.go` | |
| AC-015 | COVERED | `DiskDrivesSection.test.tsx`, `diskDrives.test.ts` | |
| AC-016 | COVERED | AC016 (3 tests incl. truncation guard) | |

Every AC has a test that would fail if the criterion were broken. QA re-read the assertions: they check events stored, dispatch count and rule id, message text, and registry row state, not just that code ran.

## Security conditions C-1 to C-8

| Cond | Verified | Evidence |
|---|---|---|
| C-1 registry cap, no eviction | yes | `evaluate.go:entryFor` returns nil at 128, sets `CapReached`, never deletes; `persistRegistry` logs debounced |
| C-2 notification cap + combined message cap | yes | `emitAll`/`emitMissing`/`emitCombinedMissing`; `CombinedMissingMessage` truncates to `MaxCombinedMessageLen` |
| C-3 durable cooldowns, 7-day prune | yes | `durableMark` uses `missing_notified_at`/`smart_notified_at`; `cooldownRetention = 7d` in `pruneStaleEntries`; restart tests |
| C-4 sanitise order, de-dup, debounced Apply error | yes | `Sanitize` = `SanitizeText`, drop Cc/Cf/Zl/Zp, trim, rune truncate; `ev.seen[serial]`; `persistRegistry` debounced |
| C-5 down drops only the table | yes | migration down file is `DROP TABLE IF EXISTS`; PG test green |
| C-6 counter clamping | yes | `clampCounter` [0, 1e9] |
| C-7 no missing on truncated snapshot | yes | `truncated` guard in `Evaluate` |
| C-8 API hardening | yes | `r.With(adminAuth)` on all 3 routes (`router.go:230-232`); `WHERE device_id=$1 AND id=$2` in GetByID/SetLabel/Delete; 4 KiB `MaxBytesReader`; `ValidateLabel`; `upsertDiskRegistrySQL` has no `label` column |

## Migration review

- Existing install (rules non-empty): each rule inserted only if no rule has that metric. Verified by PG test and by reading the SQL. Column list matches the existing `alert_rules` inserts.
- Fresh install (rules empty when 000038 runs): the `WHERE EXISTS (SELECT 1 FROM alert_rules)` guard inserts nothing, so `seedDefaultAlertRules` seeds all ten defaults. PG test confirms. Deviation 1 is correct and necessary.
- Edge: an existing install where the operator had deleted every rule would get a fresh seed on next start rather than the three rules from the migration; the seed includes them, so the outcome is the same.
- Down then up again is clean.

## Judgement of the 7 (10 listed) ADD deviations

1. Migration guard: ACCEPTED, fixes a real defect in the ADD.
2. Extra files: ACCEPTED.
3. `db.ErrNotFound` defined: ACCEPTED.
4. Testability refactors: ACCEPTED; behaviour covered.
5. Display zone: ACCEPTED, required by the repo's own TIME-12H guard.
6. Notification slot split: ACCEPTED, reasonable and tested.
7. Durable cooldown applies with no rule and survives return: ACCEPTED; QA test confirms a flapping drive cannot re-notify inside the cooldown. Side effect: inside the cooldown a repeat absence also stores no event (see note N-2).
8. Cap applies to temperature loop: ACCEPTED.
9. No valid-session router test: ACCEPTED as a note; handler-level and PG scoping cover it.
10. No operator docs: not blocking; technical writer task.

## Defects (FAIL items)

### QA-1 (regression, blocking): SMART FAILED on a drive without a usable serial, or on a removable drive, is silently dropped

- Where: `internal/server/diskhealth/evaluate.go`, `observe()` (the early return `if serial == "" || d.Removable || ev.seen[serial] { return }`), which gates `checkHealth` and `checkSectors`. `internal/server/events/generator.go:1180` `CheckDiskSmartAlerts` has no other path for SMART FAILED.
- Before the story (`e750c05`), `CheckDiskSmartAlerts` created a `disk_smart_failing` event for every drive with `SmartAvailable && SmartHealth == "FAILED"`, regardless of serial or removable. After the story such a drive yields no event, no notification, nothing. Affected: virtual disks and bridges with no serial, USB-attached drives flagged removable (an external backup disk is the realistic case), and drives whose serial sanitises to empty.
- Proof: `TestDISKHEALTH001_QA_SerialLessFailedDriveStillStoresAnEvent` in `internal/server/events/disk_alerts_qa_test.go` fails red with the skip removed (`"[]" should have 1 item(s), but has 0`). It is committed with `t.Skip` and a pointer to this defect so the suite stays green.
- FRD: FR-005 only says such drives are not *registered*. FR-008 says a FAILED drive stores an event. Nothing allows dropping health for them.
- Fix: in `observe`, for drives that are ineligible for registration, still run the health check against a transient entry (no registry write, no sector baseline, no missing logic), for example emit `FindingSmartFailed` with `Drive` built from the sanitised snapshot values (`Serial` possibly empty; `DriveLabel` already falls back to `name (model)`). The cooldown then uses the in-memory key (`durableMark` returns the stored mark, which is nil for a transient entry, so it would fire on every snapshot; use the in-memory cooldown for transient findings, keyed by `deviceID:smart:<name>` as before). Then remove the `t.Skip`.

## Notes (non-blocking)

- N-1: At the 128-entry registry cap, a SMART FAILED on a not-yet-registered drive is also dropped (`entryFor` returns nil before `checkHealth`). Same root cause and same fix as QA-1; the cap is only reachable after more than 128 distinct serials on one device.
- N-2: A repeat absence inside the durable missing cooldown stores no event (the finding is dropped before event creation), and `missing_alerted` stays false so the later return is silent. Intentional per deviation 7; recorded for the operator-docs writer.
- N-3: `Apply` writes the full loaded state (including `missing_notified_at`, `smart_notified_at`), so two concurrent telemetry snapshots for one device can overwrite each other's notified-at. Telemetry per device is serial in practice; low risk.
- N-4: No router-level test with a valid session (deviation 9).
- N-5: The PG-gated tests take about 33 s each on this machine (migrate from scratch each time); slow but correct.

## Adversarial probes run

| Probe | Result | Test |
|---|---|---|
| Serial only control characters | not registered, nothing marked missing | QA ControlOnlySerial (pass) |
| Duplicate serials in one snapshot | one event, one dispatch | QA DuplicateSerials (pass) |
| Missing, returns, vanishes again inside cooldown | one notification only | QA MissingReturnsThenVanishes (pass) |
| First snapshot with nonzero sector counts | silent baseline; rise by 1 notifies | QA FirstSnapshot (pass) |
| `disk_missing` rule disabled | event stored, no dispatch | QA Disabled (pass) |
| Device in rule's exclude list | event stored, no dispatch | QA Excluded (pass) |
| SMART FAILED, serial empty | event dropped | QA-1 (red, skipped) |

## Tests Added by QA

| File | Tests | Covers |
|---|---|---|
| `internal/server/events/disk_alerts_qa_test.go` | 7 (6 pass, 1 skipped for QA-1) | AC-003, AC-006, AC-007, AC-009, FR-008, FR-015, FR-022 |

## Deviations from ADD

None beyond the ten listed in the implementation report, all judged above.

## Deviations from FRD

QA-1: FR-008 behaviour regressed for drives that FR-005 excludes from the registry.

## Verdict Rationale

All 16 ACs are covered, all suites are green and all eight security conditions are implemented. FAIL is issued for QA-1: a real regression of pre-existing alerting (a failing external or serial-less drive used to produce an event and now produces nothing) with a reproducing test. The fix is small and local to `observe`.

## Action Required

1. Fix QA-1 in `internal/server/diskhealth/evaluate.go` `observe()` as described (and cover N-1 at the same time), then remove the `t.Skip` in `TestDISKHEALTH001_QA_SerialLessFailedDriveStillStoresAnEvent`, add a removable-drive variant, and re-run `go test ./... -count=1`.

---

## Re-test (commit 7797ee8, QA-1 and N-1 fix)

**Final verdict: PASS WITH NOTES.**

Diff reviewed (`evaluate.go`, `plan.go`, `disk_alerts.go`, QA test file):
- `observe` sends serial-less, removable and at-cap drives to `checkUnregisteredHealth`, which emits only `FindingSmartFailed` with `Unregistered: true`, built from sanitised snapshot values. No registration, baseline, missing or return logic runs for them, and sector findings are still not raised for them.
- `RecordEmitted` ignores unregistered findings (no registry write), `durableMark` returns "not durable" for them, and `memoryKey` uses `name:<kernel name>` so the cooldown is in memory per device and drive name, as before the story.
- Registered-drive paths: the diff does not touch `entryFor`, `checkReturn`, `checkHealth`, `checkSectors`, `markAbsentDrives` or the emitter's registered cooldown logic. The only reordering is the duplicate-serial check, which still runs first for eligible drives. All earlier AC and QA tests still pass.

Runs:
- `go vet ./...` clean; `go test ./... -count=1` all packages ok.
- The previously skipped `QA_SerialLessFailedDriveStillStoresAnEvent` now passes, plus the new `QA1_SerialLessFailedDriveNotifiesOncePerCooldown`, `QA1_RemovableFailedDriveStillStoresAnEvent` and `QA1_FailedDriveAtTheRegistryCapStillStoresAnEvent` (all pass; 0 skipped in the story tests).
- Web untouched: `npm run test:run` 158 files, 2753 tests pass.
- PG tests were not re-run (no repo, migration or SQL change in 7797ee8).

QA-1 and N-1 are closed. Remaining notes N-2 to N-5 are unchanged and non-blocking.
