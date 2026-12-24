# Implementation Report

**Story ID:** DISK-HEALTH-001
**Title:** Drive health alerts that reach the phone and name the physical drive
**Engineer:** Senior Dev Agent (Sonnet 5.5)
**Date:** 2026-12-24
**Branch:** `feat/disk-health-001`, from origin/main v2.92.0 (`45fab27`). Nothing pushed, tagged or deployed.
**Inputs followed:** FRD revision 2, ADD revision 2 (section 7 supersedes earlier text), security review conditions C-1 to C-8.

## Detected stack

| File | Result |
|---|---|
| `go.mod` | Go module `github.com/DesyncTheThird/rIOt`; testify; pgx; golang-migrate. |
| `web/package.json` | React 19, TypeScript, Vite, vitest with Testing Library. No `lint` script, so `npx tsc --noEmit` is the static check. |
| Database | PostgreSQL. PG-gated tests ran against a throwaway `postgres:16-alpine` container named `riot_disk_health_test_pg` (database `riot_test`), because the helper skips without `RIOT_TEST_PG_URL`. |

There is no `CLAUDE.md` or `AGENTS.md` in this repository; conventions were taken from the commit log and existing code.

## Completed Components

| Commit | Files | Notes |
|---|---|---|
| `70f1114` | `internal/agent/collectors/hardware.go`, `hardware_smart_test.go`, `internal/models/telemetry.go`, `internal/models/events.go` | `SmartOfflineUncorrectable` (attribute 198). `enrichDrivesSMART`'s per-drive parse is extracted to `applySmartctlJSON`, and the throttle overlay to `overlaySMART`, so both are unit-testable without `sudo smartctl` or sysfs. The three new event types are added here too. |
| `18d371d` | `cmd/riot-server/migrations/000038_disk_drive_registry.{up,down}.sql`, `internal/models/disk_registry.go`, `internal/server/db/interfaces.go`, `disk_registry_repo.go`, `disk_registry_repo_pg_test.go` | Table with the AD-014 columns, guarded default rules, `DiskRegistryRepository`, pgx repo (`Apply` is one transaction and one batch and never writes `label`; `SetLabel`, `Delete`, `GetByID` are `WHERE device_id=$1 AND id=$2`; zero rows gives `db.ErrNotFound`). Down drops only the table (C-5). |
| `53791b9` | `internal/server/diskhealth/{constants,sanitize,label,plan,evaluate,messages}.go` and tests | Pure package: `Evaluate`, `Plan`, `Finding`, `DriveLabel`, `ValidateLabel`, `Sanitize`, `BadSectorTotal`, `Message`, `CombinedMissingMessage`, all caps as named constants. |
| `f001127` | `internal/server/events/generator.go`, `disk_alerts.go`, `disk_alerts_test.go`, `internal/testutil/mocks_disk_registry.go` | `SetDiskRegistry`, rewritten `CheckDiskSmartAlerts`, durable cooldowns, notification cap and combined missing event, `cooldownRetention = 7d` in `pruneStaleEntries`, registry-less and load-failure fallbacks. |
| `9ea716e` | `internal/server/events/templates.go`, `internal/server/server.go`, `disk_health_seed_test.go` | Templates (AD-011), defaults in `seedDefaultAlertRules` (now fed by `defaultAlertRules()`), server wiring. |
| `81350fb` | `internal/server/handlers/disk_drives.go`, `handlers.go`, `internal/server/router.go`, tests | `GET`/`PUT`/`DELETE /api/v1/devices/{id}/disk-drives[/{did}]`, each `r.With(adminAuth)`, 4 KiB `MaxBytesReader`, null or missing label is 400. |
| `601884e` | `web/src/...` | `DiskDrivesSection` (label inline edit, serial, Missing rows, Forget with confirm), `utils/diskDrives.ts`, API client and types, metric lists, event labels, demo client. |
| `b426375` | `diskhealth/messages.go`, `events/generator.go`, `server.go` | Fix: the guard `TestTIME12H_OQ001_NoTwentyFourHourHumanLayouts` rejected a 24-hour layout literal in the missing message. It now uses `models.FormatDisplayMinute` in the server display zone (`Generator.SetDisplayZone`). |

`go.mod` and `go.sum` are unchanged. No new dependency. No new environment variable.

## AC to test map

Go tests are named `TestDISKHEALTH001_ACnnn_...`; frontend tests use `[DISK-HEALTH-001 AC-015]` describe names.

| AC | Test file | Tests | Status |
|---|---|---|---|
| AC-001 | `internal/agent/collectors/hardware_smart_test.go` | `AC001_AgentParsesOfflineUncorrectable` (attributes 5, 197, 198 fixture; absent 198 stays nil; invalid JSON) | pass |
| AC-002 | same | `AC002_ThrottleOverlayKeepsOfflineUncorrectable` | pass |
| AC-003 | `internal/server/diskhealth/evaluate_test.go` | `AC003_FirstSnapshotRegistersEligibleDrives` (empty, blank and removable skipped), `AC003_ExistingEntryIsRefreshedNotReRegistered` | pass |
| AC-004 | `internal/server/events/disk_alerts_test.go` | `AC004_SmartFailedNotifiesThroughItsRuleOncePerCooldown`, `AC004_SmartCooldownSurvivesARestart`, `AC004_RuleCooldownAndScopeAreHonoured`, `AC004_RuleWithNotifyOffStoresButDoesNotDispatch`, `AC004_WithoutARegistryTheSmartRuleStillNotifies`, `AC004_RegistryLoadFailureStillReportsAFailingDrive` | pass |
| AC-005 | same | `AC005_SmartFailedWithoutRuleStoresEventOnly` | pass |
| AC-006 | `evaluate_test.go`, `disk_alerts_test.go` | diskhealth: `AC006_BadSectorBaselineGrowthAndDecline`, `AC006_OfflineUncorrectableCountsTowardTotal`, `AC006_NoSmartReadingLeavesTheBaselineAlone`, `AC006_CountersAreClampedBeforeSumming`. events: `AC006_BadSectorsRiseNotifiesWithTheIncrease` (3 to 5, value 2, message has 3 and 5, then 4 recorded silently), `AC006_SectorGrowthInsideCooldownIsStillRecorded`, `AC006_SectorsWithoutARuleStoreAnEventOnly` | pass |
| AC-007 | `evaluate_test.go`, `disk_alerts_test.go` | `AC007_AbsentDriveIsMarkedThenReportedAfterGrace` (grace boundary exact), `AC007_MissingFindingKeepsLabelAndLastKnownIdentity`, events: `AC007_MissingDriveReportedAfterGraceWithSerialAndLabel` (also durable cooldown across a restart), `AC007_MissingWithoutARuleStoresOneEventPerDay` | pass |
| AC-008 | both | `AC008_EmptyOrIneligibleSnapshotMarksNothingMissing` (4 shapes), events: `AC008_EmptySnapshotMarksNothingMissing` | pass |
| AC-009 | both | `AC009_ReturnIsReportedOnlyAfterAMissingEvent`, `AC009_RecordEmitted...` (2), events: `AC009_ReturnAfterAMissingEventIsInfoAndNeverNotified`, `AC009_ReturnBeforeAnyMissingEventIsSilent` | pass |
| AC-010 | `evaluate_test.go`, `messages_test.go`, `disk_alerts_test.go` | `AC010_DriveLabelFormat` (7 shapes), `AC010_DescribeDriveUsesRegistryLabelOrFallback`, `AC010_MessagesNameTheDriveByLabelAndSerial`, `AC010_CombinedMissingMessageIsCappedAtMaxLength`, events: `AC010_TemperatureMessageNamesTheDrive`, `AC010_TemperatureOfASerialLessDriveKeepsNameAndModel`, `AC010_MissingMessageShowsTimeInTheDisplayZone` | pass |
| AC-011 | `diskhealth/label_test.go`, `handlers/disk_drives_test.go` | `AC011_ValidateLabel`; handlers: `AC011_ValidLabelIsStoredAndTrimmed`, `AC011_EmptyLabelClearsIt`, `AC011_InvalidLabelsAreRejectedWith400` (9 bodies, stored label unchanged), `AC011_LabelOf64CharactersIsAccepted`, `AC011_OversizedBodyIsRejected`, `AC011_UnknownDriveIs404`, `AC011_NonNumericIDIs400` | pass |
| AC-012 | `handlers/disk_drives_test.go`, `db/disk_registry_repo_pg_test.go` | `AC012_DeleteForgetsTheDrive`, `AC012_ForgottenDriveReRegistersOnTheNextSnapshot`, pg: `AC012_Repo_ForgetThenReRegister` | pass |
| AC-013 | `db/disk_registry_repo_pg_test.go` | `AC013_MigrationAddsDefaultRulesOnExistingInstall`, `AC013_MigrationDoesNotDuplicateExistingMetric`, `AC013_MigrationLeavesFreshInstallRulesForTheSeed`, `AC013_DownDropsTableAndKeepsEveryRule` (down, then up again) | pass against PG 16 (skip without `RIOT_TEST_PG_URL`) |
| AC-014 | `internal/server/disk_health_seed_test.go` | `AC014_FreshInstallSeedsTheThreeDiskRules`, `AC014_SeededDiskRulesMatchTheirTemplates` | pass |
| AC-015 | `web/src/components/DiskDrivesSection.test.tsx`, `web/src/utils/diskDrives.test.ts` | label shown and editable (Enter, blur, Escape, clear, unchanged, server error, 64 limit), serial shown, Missing row with last seen, Forget with confirm, cancel; merge by serial | pass |
| AC-016 | `evaluate_test.go`, `disk_alerts_test.go` | `AC016_OnlyTheFirst64DrivesAreProcessed`, `AC016_TruncatedSnapshotMarksNothingMissing` (AD-018), events: `AC016_OnlyTheFirst64DrivesAreRegistered` | pass |
| FR-007 | pg | `FR007_Repo_DeviceDeleteCascades` | pass |
| FR-029 / C-8 | `internal/server/router_disk_drives_test.go`, `handlers/disk_drives_test.go` | 401 without a session, with only a device key and with a forged cookie, for each of the three routes through the real `setupRouter`; `FR027_AnotherDevicesDriveIs404AndUntouched`; pg: `Repo_AddressingByIDIsScopedToTheDevice` | pass |
| C-1, C-2, C-3, C-4, C-6 | `diskhealth` and `events` tests | `RegistryCapRegistersNoNewSerialAndEvictsNothing` (both layers), `NotificationCapCombinesMissingDrives`, `NotificationCapStoresOverflowSmartEventsWithoutNotifying`, `NotificationCapReservesASlotForMissingDrives`, `*CooldownSurvivesARestart`, `PruneKeepsCooldownsForSevenDays`, `Sanitize` (12 cases) and rune-boundary test, `DuplicateSerialsInOneSnapshotKeepTheFirst`, `AgentStringsAreSanitisedAndCapped`, `AgentSuppliedTextIsSanitisedInMessages`, `CountersAreClampedBeforeSumming` | pass |

## Test run output

| Check | Result |
|---|---|
| `go vet ./...` | clean |
| `go test ./... -count=1` (no PG) | 37 packages ok, 0 failed. 70 top-level `DISKHEALTH001` tests pass (139 with subtests); 8 PG-gated tests skip |
| PG-gated `DISKHEALTH001` tests, `RIOT_TEST_PG_URL=.../riot_test` | 8 of 8 pass |
| PG-gated `TestEX_Repo_PG_MigrationUpDownUp` (a pre-existing test that migrates down through 000038) | pass. The rest of the PG-gated `db` package was not run in full: each PG test takes about 30 s on this machine and the whole package exceeds 40 minutes |
| `cd web && npm run test:run` | 158 files, 2753 tests passed |
| `cd web && npx tsc --noEmit` | clean |
| `cd web && npm run build` | built (the existing chunk-size warning only) |

## Deviations from the ADD

Each of these should get architect review.

1. **Migration guard (AD-004).** The up migration inserts each default rule only `WHERE EXISTS (SELECT 1 FROM alert_rules) AND NOT EXISTS (... metric = ...)`. As specified (only the NOT EXISTS guard), a fresh install would run the migration against an empty `alert_rules`, insert the three disk rules, and `seedDefaultAlertRules` (which seeds only when the table is empty) would then skip all seven original defaults. The extra guard keeps FR-021 ("existing installs") and AC-014 ("fresh install seeds three") both true. Covered by `AC013_MigrationLeavesFreshInstallRulesForTheSeed`.
2. **Files outside ADD section 4.** `internal/server/events/disk_alerts.go` (the emitter, to keep `generator.go` small), `internal/server/diskhealth/messages.go`, `internal/testutil/mocks_disk_registry.go` (fake repo), `web/src/components/DiskDrivesSection.tsx` and `web/src/utils/diskDrives.ts` (the table is extracted from the 1900-line `DeviceDetail.tsx` instead of growing it), `web/src/api/demo-client.ts` and `demo-parity.test.ts` (the typed `ApiClient` shape and the parity test require every mutator in the demo client), `web/src/components/ui/labels.test.ts` (event-type count 56 to 59), `web/src/utils/eventCategory.ts` (+ test; the new types join the security set).
3. **`db.ErrNotFound` did not exist**; the ADD refers to it. It is defined in `disk_registry_repo.go`.
4. **Refactors for testability.** `enrichDrivesSMART` split into `applySmartctlJSON`; `collectDiskDrivesThrottled`'s overlay into `overlaySMART`; `seedDefaultAlertRules` takes its list from `defaultAlertRules()`. Behaviour unchanged.
5. **Display zone (TIME-12H-001 guard).** `Message(f, loc)` and `Generator.SetDisplayZone`, wired in `server.go`. The ADD did not mention it; the repo's own guard test requires it.
6. **Notification cap detail (AD-013).** The ADD leaves open how SMART and missing findings share the 5 slots. Implemented: when any missing finding is due, one slot is reserved for the missing group, so SMART notifications use at most 4; unused slots carry over to missing drives; missing drives beyond the slots left (minus one) become one combined event. Folding happens only when the missing rule would notify; with no rule or notify off, each drive gets its own stored event.
7. **Durable cooldown scope.** `missing_notified_at` and `smart_notified_at` drive the cooldown whenever the registry loaded, with the rule's cooldown or the AD-003 default (1 h SMART, 24 h missing), also when no rule matches. `missing_notified_at` is kept when a drive returns, so a flapping drive cannot notify more often than the cooldown. Bad-sector findings use the in-memory cooldown (as specified).
8. **64-drive cap applies to the temperature loop too**, since it shares the truncated list.
9. **Router-level tests** cover the unauthenticated cases (401, device key only, forged cookie). A valid-session round trip through the real router is not tested because `Server.DiskRegistryRepo` is the concrete pgx type; the handler chain with a valid identity is covered at handler level, the repo scoping by the PG tests.
10. **README and operator docs** for the three new alert rules are not written (ADD section 4 assigns them to the technical writer).

Pre-existing, not changed: `DeviceProbeRepo.Delete` (`WHERE id = $1` only), as instructed. The `disk_smart_temp` cooldown key is per rule, not per drive, as before.

## Notes for QA

- Drives without a serial, `removable` drives, and drives whose serial is empty after sanitising are never registered, so they can never be reported missing (FR-005).
- A drive appears Missing in the dashboard from the first absent snapshot, but an event and notification come only after 5 minutes (`MissingGrace`). Telemetry cadence, not the 4 h SMART interval, sets the pace; SMART values and the bad-sector total stay cached between smartctl runs, so growth shows up at the SMART interval.
- First deploy: every drive is a silent baseline; no alert storm is expected. A drive registered by an old agent has a NULL baseline until its first SMART reading (old agents lack attribute 198 and send nothing for it, treated as 0).
- To probe: pull a drive (or stop the agent's SMART data), wait 5+ minutes, see one `disk_missing` event and one notification naming label and serial; replug and see `disk_returned` (info, no notification). Label a drive, rename its kernel name by rebooting, confirm the label follows the serial. Click Forget on a Missing row and confirm it vanishes.
- The throwaway PG container `riot_disk_health_test_pg` (port 55432) was started by this run and stopped at the end; Ryan can remove it.

## QA-1 fix (after QA)

QA found that SMART FAILED on a drive with no usable serial, a removable drive, or a drive blocked by the registry cap was dropped (a regression against the pre-story `disk_smart_failing` event). `diskhealth.Evaluate` now emits `FindingSmartFailed` for such drives from the sanitised snapshot values (`Finding.Unregistered = true`): no registration, no sector baseline, no missing logic, and `RecordEmitted` ignores them. The generator uses the in-memory cooldown keyed per device and drive name (rule cooldown when a rule matches, else 1 h) and notifies through a matching `disk_smart_health` rule. Tests: `QA_SerialLessFailedDriveStillStoresEvent` (skip removed), `QA1_SerialLessFailedDriveNotifiesOncePerCooldown`, `QA1_RemovableFailedDriveStillStoresAnEvent`, `QA1_FailedDriveAtTheRegistryCapStillStoresAnEvent`.
