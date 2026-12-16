# QA Report: PATCH-DASH-001 slice 3 (Agent data)

**Story ID:** PATCH-DASH-001, slice 3 of ADD section 12.1
**QA Engineer:** QA Agent
**Date:** 2026-12-15
**Branch:** `feat/patch-dash-s3-agent-data` (commits after 0f1cc00)
**Verdict:** PASS WITH NOTES

No acceptance criterion is missing, nothing is red, and no defect blocks the slice. QA found two wiring gaps and three constants that no test pinned. QA closed them with tests (below). Five notes remain for slices 4 to 6.

---

## Test Run Summary

| Run | Result |
|---|---|
| `go test -count=1 ./...` on Windows, base of the review (before QA tests) | 31 packages ok, 0 failed |
| `go test -count=1 -v ./...` on Windows, with QA tests | 2,994 top-level passing, 0 failing, 93 skipped (3,622 sub-tests passing). The skips are Linux-only and DB tests |
| `go vet ./...`, `GOOS=linux go vet ./...`, `GOOS=darwin go vet ./...` | clean. `GOARCH=386` and `GOARCH=arm` vet of `internal/agent` and `internal/models` also clean |
| `go build ./cmd/riot-agent` (output to scratch, never executed) | linux/amd64, linux/386, linux/arm64, linux/armv7, linux/armv6, darwin/amd64, darwin/arm64, windows/amd64: all build |
| Linux, `golang:1.26`, `go test -race -count=1 -timeout 40m ./internal/agent` (as the CI job: `go test -race -count=1 ./...`), source from `git archive HEAD` | **ok in 805 s**, exit 0, no failure. The developer's gap (run cut off at 800 s) is closed. Base 0f1cc00 was not needed because nothing failed |
| Linux `-race -count=1` of `./internal/agent/collectors` (106.5 s), `./internal/models`, `./internal/server/handlers`, `./internal/server/scoring` with QA tests | ok |
| Linux `-run PD_` over agent, collectors, models, handlers | 40 top-level and 146 sub-tests passing, 0 failed, 0 skipped. This includes the QA `Collect` test, which skips on Windows |
| Linux `GOARCH=386 -run PD_` agent, collectors, models | ok |

Coverage was not measured (the repository has no coverage gate). Flaky tests: none seen. The Windows suite ran three times (developer, QA, QA with QA tests) with identical results. Note: the committed blobs of this repository have CRLF line endings (`git archive` shows it), so `gofmt -l` on a checkout flags every file; this is not a defect of this slice. With CR removed, all files changed or added by the slice and by QA are gofmt-clean.

No container is left running (`riot_qa3_*`, all `--rm` or stopped by name). One Docker volume, `riot_qa3_gomod` (Go module cache), remains; remove with `docker volume rm riot_qa3_gomod`.

## Real apt output

QA recorded `LC_ALL=C apt list --upgradable` itself (script `rec.sh`, not committed) in `debian:bookworm-slim` (apt 2.6.2), `debian:trixie-slim` (apt 3.0.4) and `ubuntu:24.04` (apt 2.8.4), against local `file:` archives plus, on Ubuntu, the real noble archives. The set holds: a package on hold, a foreign-architecture package (`i386`), a local-only package (installed from a `.deb`, offered by no archive), one package offered by two archives, one with `-security` only in its name, an archive without a `Suite`, `g++` and `libfoo++1`. Fixtures: `internal/agent/collectors/testdata/apt_list_upgradable_qa_*.txt`.

Findings from the recordings (all three apt versions print the identical format):

- A held package is listed as upgradable and so counts as pending (as before).
- A package offered by two archives prints `twosrc/stable,stable-security`; the parser reports one row, security yes.
- A foreign-architecture row prints without the architecture in the name (`foreign/stable,stable 2.0 i386`). Two source files offering the same suite print `stable,stable`; the parser reports that text as printed.
- A local-only package is not listed.
- An archive with no `Suite` prints `unknown`; the parser reports no source and no security value.
- Ubuntu prints `noble-updates,noble-security` and `noble-security`; both count as security.

All parsed as the design says.

## AC Coverage Audit

| AC ID | Status | Tests covering it | Gap |
|---|---|---|---|
| AC-001 | COVERED | `TestParseAptUpgradable_PD_AC001_*` (developer, 3 tests); QA: `..._QA_RealAptOutputWithHoldForeignLocalAndTwoArchives` (3 apt versions), `..._QA_AnySecuritySuiteInAnyPositionIsSecurity` (8), `TestLimitReported_PD_AC001_QA_...` | Before QA the rule "any suite, any position" was not pinned (mutant M04 survived). Now killed |
| AC-002 | COVERED | `TestParseAptUpgradable_PD_AC002_*`; QA hostile and broken output | none |
| AC-003 | COVERED | `TestCollectAPT_PD_AC003_*`, `TestCollectDNF_PD_AC003_*`; QA dnf partial output | none. See note N1 on what dnf now reports |
| AC-004 | COVERED (agent side) | `TestApplyListsFreshness_PD_AC004_*`; QA future stamp and unreadable root | the "Can't tell" state is slice 4 and 5 |
| AC-010 | COVERED (data side) | `TestUpdateInfo_PD_AC010_*`, QA `TestTelemetryIngest_PD_AC010_QA_*`, old-server decode (below) | server rendering is later |
| AC-011 | COVERED (agent side), after QA | developer limit tests; QA `TestLimitReported_PD_AC011_QA_LimitsAreTheNumbersInTheDesign`, `TestCollect_PD_AC011_QA_CollectItselfAppliesTheCutAndTheLimits`, `TestTelemetryIngest_PD_AC011_QA_WorstCaseAgentReportFitsEveryBodyLimit` | **Before QA: PARTIAL.** `Collect` calling `keepSecurityRows` and `LimitReported` was untested (both calls could be deleted with the suite staying green), and four numeric limits were tested through their own constants. Closed by QA. The server ingest side is slice 4 |
| AC-052 | COVERED (agent and helper) | `TestDerivePatchActions_*`, `TestStampPatchActions_*`, `TestHelperCapabilities_*`, `TestReportPatchActions_*`, QA cache and hostile answers | server and web parts are later |
| AC-054 | COVERED (agent side) | `TestCleanUpdateText_PD_AC054_*`; QA invalid UTF-8, bidi, NUL, markup, 10 MiB line | rendering is slice 5 |
| AC-074 | COVERED (item fields) | `TestCollectAPT_PD_AC074_*` | row text and dialog are slice 5 |

## Mutation checks

Each mutation was applied to production code with a one-line edit, `go test -run PD_` was run over agent, collectors, models and handlers, and the file was restored from git (`git status` clean afterwards). 49 mutants in total.

| # | Mutation | Result |
|---|---|---|
| M01 | security taken from the line text (`-security` anywhere) | killed: `TestParseAptUpgradable_PD_AC001_OnlyTheSuiteDecidesSecurity` and the recordings |
| M02 | suite `unknown` treated as known | killed: `..._PD_AC001_ReportsBothVersionsSourceAndSecurity`, QA recordings |
| M03 | `unknown` next to a known suite reads as `no` | killed: `..._PD_AC002_UnknownValuesStayEmpty` |
| M04 | only the last suite decides security | **survived** in the developer suite; killed by QA `..._QA_AnySecuritySuiteInAnyPositionIsSecurity` |
| M05 | apt non-zero exit not failed | killed: `TestCollectAPT_PD_AC003_FailedCheckIsNotZero` |
| M06 | apt check_failed never set | killed: same test (3 cases) |
| M07 | dnf exit 100 treated as failure | killed: `TestCollectDNF_PD_AC003_OnlyExitZeroOrOneHundredIsACheck` |
| M08 | dnf exit 1 accepted | killed: same test, QA dnf test |
| M09 | failed `--security` query does not set check_failed | killed: same test and QA |
| M10 | failed `dnf check-update` does not set check_failed | killed: same test |
| M11 | `LC_ALL=C` dropped | killed: `TestCollectAPT_PD_AC003_RunsTheSameCommandInTheCLocale` |
| M12 | platform never set | killed: `TestCollectAPT_PD_AC074_*` |
| M13 | platform by substring | killed: `TestCollectAPT_PD_AC074_*` (similar name) |
| M14 | last_check_time = now | killed: `TestApplyListsFreshness_PD_AC004_*` and QA |
| M15 | last_check_time never set | killed: same |
| M16 | last_check_time not UTC | killed: `..._LastCheckTimeIsTheTimeFreshnessUsed` |
| M17 | `keepSecurityRows` sorts nothing | killed: `TestCollect_PD_AC011_TheCutKeepsSecurityRows` |
| MC1 | `Collect` no longer calls `keepSecurityRows` | **survived** in the developer suite (checked on `git archive HEAD` in the container); killed by QA `TestCollect_PD_AC011_QA_CollectItselfAppliesTheCutAndTheLimits` (Linux with apt only) |
| MC2 | `Collect` no longer calls `LimitReported` | **survived** in the developer suite; killed by the same QA test |
| M18 | `MaxUpdateRows` 1001 | **survived** in the developer suite (tests use the constant); killed by QA literal-number tests |
| M19 | `MaxUpdateTextRunes` 129 | killed: `TestCleanUpdateText_PD_AC011_*` |
| M20 | `MaxHeldNames` 1001 | **survived**; killed by QA |
| M21 | `MaxPatchActions` 9 | **survived, equivalent mutant**: only three known actions exist, so the cap of 8 cannot be reached. QA test pins that fact (`knownPatchActions` has 3 entries) so a fourth action forces a real test |
| M22 | `MaxPendingUpdatesTotal` 1,000,001 | **survived**; killed by QA |
| M23 | format characters (Cf) kept | killed: bidi tests, QA hostile test |
| M24 | control characters kept | killed: QA hostile test (the developer test also detects it; first pass output was binary and read as unclear) |
| M25 | invalid UTF-8 kept | killed: QA hostile test, developer test |
| M26 | total not raised to the rows kept | killed: `TestLimitReported_PD_AC011_RowsTotalAndText` |
| M27 | platform not checked | killed: `..._HeldListsPlatformAndActions` |
| M28 | security value not checked | killed: `..._RowsTotalAndText` |
| M29 | patch_actions not normalised in `LimitReported` | killed: developer and QA |
| M30 | duplicate actions kept | killed: `TestPatchActionList_PD_AC052_*`, `..._HeldListsPlatformAndActions` (first run was an invalid mutant that did not compile; redone) |
| M31 | empty list encodes as `null` | killed: `..._AbsentEmptyAndListedStayDistinct` |
| M32 | unknown actions kept | killed: `..._HostileInputNeverFailsTheDecode` |
| M33 | rows with an empty name kept | killed: `..._RowsTotalAndText` |
| M34 | agent claims to send `check` | killed: `TestPatchActionTable_PD_AC052_ThisAgentSendsNoNewActionYet`, `TestStampPatchActions_*` |
| M35 | unreadable helper answer still lists actions | killed: `TestDerivePatchActions_PD_AC052_*` |
| M36 | wrong request version for an action | killed: same |
| M37 | `stampPatchActions` call removed from `collectAll` | killed: `TestCollectAll_PD_AC052_*` |
| M38 | dnf reports no `patch_actions` | killed: `TestStampPatchActions_*` |
| M39 | cache never expires | killed: `TestHelperCapabilities_PD_AC052_*` |
| M40 | cache ignores the stat signature | killed: same |
| M41 | cache off | killed: same |
| M42 | held lists unlimited | killed: `..._HeldListsPlatformAndActions` |
| M43 | `other_holds` names not cleaned | killed: same |
| M44 | `source` not cleaned | killed: hostile tests |
| M45 | other package managers get `patch_actions` | killed: `TestStampPatchActions_*` |
| M46 | row limit off by one (`>`) | killed: several |
| M47 | text limit off by one | killed: several |

Result: of 49 mutants, 7 survived the developer suite (M04, MC1, MC2, M18, M20, M21, M22). After the QA tests, 0 survive except M21 (equivalent).

## Probes beyond the tests

**Old and new together.**
- *Old server, new report:* the worst-case new report (below) was decoded and stored by the unmodified base-commit handler (`ingestUpdates` from `telemetry_patchflow_test.go`, run in a `git archive 0f1cc00` tree): 200, 1,000 rows kept, `is_security` true, no warning. The new keys are ignored (plain `json.Decoder`, no `DisallowUnknownFields`).
- *New report, current server (slice 2) ingest:* QA test posts it through `ingest.New().Middleware` (25 MiB cap) and `Handlers.Telemetry`: 200, every new field stored, `patch_actions: []` kept as present and empty, absent stays absent, hostile `patch_actions` values never reject.
- *Worst case:* 1,000 rows of four 128-character strings of `<` (JSON writes six bytes per `<`), plus both held lists at 1,000 names of 128 `<`: **4,704,345 bytes** for the `updates` section. The impl report states "below 3.3 MB"; that figure counts the rows only, the held lists add about 1.5 MB. 4.7 MB is below the agent's 6 MiB guard and far below the server's 25 MiB body cap and 20 MB snapshot cap. The agent guard drops only container logs and the journal, then logs an error and sends anyway, so nothing is rejected. See N3.
- *Wrong JSON types in the new plain fields* (`check_failed` as a string, `platform` as a number, `security` as a boolean, `source` as a list) make the current server answer 400 for the whole report, which a device-key holder can only do to its own device. AD-011 says the server never rejects. Slice 4 owns the server decode. QA test `..._QA_OldAndNewReportsMeetTheCurrentServer` records the 400 as a characterization so slice 4 sees it change.

**Existing readers.** Searched Go and web for `IsSecurity`, `PendingSecurityCount`, `PendingUpdates`, `Updates`, `LastCheckTime`:
- *Alerts and events:* no alert reads these fields (`events/generator.go` reads only reboot-required).
- *Auto-patch (`checkAutoPatch`):* reads `PendingUpdates` only. On apt it is the same count as before. No automatic run changes on an ordinary apt host.
- *Scoring engine* (`patching`): reads `PendingSecurityCount` and `PendingUpdates`. `PendingSecurityCount` now counts rows whose suite ends in `-security`, instead of any line containing `-security`. On an ordinary Debian or Ubuntu host the values are the same, because the suite text was what matched. They differ only when a package name contains `-security` (for example `debian-security-support`, which is on many Debian hosts): the old count was one too high there, so a score "Pending security updates" finding can now pass where it failed. This is the change the ADD asks for (AD-010) and the CHANGELOG states it.
- *`fleet.go`, `security.go` (`pending_security_count`), `patch_badge.go`:* same inputs, same reasoning. `heldWithUpdate` reads the rows by name; rows are now capped at 1,000 (N5).
- *Web:* `is_security` was always false on apt, so the "Security" column in `FleetOverview.tsx` and `DeviceDetail.tsx` showed `-` for every apt row and now shows "Yes" for security rows. Visible, correct, not an alert.
- *Apt row counting:* the old parser counted any line containing `/` or `upgradable`; the new one requires a name, a suite and a version. Real stdout has only `Listing...` and package rows, so counts are equal on all recordings.
- dnf: see N1.

**dnf.** QA tests show: exit 1 with usable rows now reports 0 rows, 0 pending, 0 security and `check_failed` (the old code parsed that partial output and showed counts). Exit 100 with a failed `--security` query keeps the total and rows but reports `pending_security_count` 0 and empty `security` per row, with `check_failed`. Intended by AD-010 for the new state; N1 explains the effect on today's readers.

**Capability cache** (QA tests, `patch_actions_qa_test.go`):
- helper missing: the trust check fails before any process starts, answer `[]`, cached ten minutes; five reports, one probe.
- helper installed after a miss: the stat signature changes, probed at once.
- helper replaced: probed at once. Helper hanging: `capabilitiesAt` cuts at 5 s plus 1 s wait (developer test at 150 ms); the failure is cached ten minutes, so a hang costs at most one 6 s probe per window.
- empty or nil signature: no cache, the helper is started on every report. On Linux the signature is empty only when `Lstat` has no `Stat_t`, which does not happen; documented by test.
- probe cut by a cancelled context: the failure is cached for ten minutes as "helper unreadable" (N2).
- a host with an extra updater (DietPi) starts the helper twice per window, once for `extraRootFacts` and once for `helperCapabilities` (N2). The impl report says one.
- the probe reads no policy file and runs no `systemctl` or package manager.

**Hostile text.** Package text with invalid UTF-8, bidi controls, NUL, ESC, markup, a 10 MiB line, Windows line ends, no final newline and an empty stdout with exit 0: no panic, no unbounded field, output valid UTF-8 after `LimitReported`. An empty stdout with exit 0 reads as a clean zero (apt prints `Listing...` first, so a header check could tell it from a cut pipe; N4).

**Time.** A lists directory dated 30 days in the future is reported as that time unchanged (UTC); AD-010 U4 makes the server treat "more than 5 minutes ahead" as Can't tell, so slice 4 must do it. A missing lists directory gives stale and no time (developer test). An apt root that cannot be stat'ed gives no time.

## Tests Added by QA

All commented "Added by QA Engineer" and reference their AC.

| File | Covers |
|---|---|
| `internal/agent/collectors/updates_patchdash_qa_test.go` | AC-001 (three recorded apt versions, any-position security), AC-002, AC-003 (dnf partial output), AC-004 (future stamp, unreadable root), AC-011 (`Collect` applies the cut and limits, Linux with apt), AC-054 (hostile text) |
| `internal/agent/collectors/testdata/apt_list_upgradable_qa_apt2.6.2.txt`, `..._apt3.0.4.txt`, `..._ubuntu24.04.txt` | recorded fixtures |
| `internal/models/telemetry_patchdash_qa_test.go` | AC-011 (limits as literal numbers and boundaries), AC-052 (duplicates, the cap of 8), AC-001 (security value) |
| `internal/agent/patch_actions_qa_test.go` | AC-052 (probe counts: missing, replaced, empty signature, cancelled, extra updater; hostile helper answers) |
| `internal/server/handlers/telemetry_patchdash_qa_test.go` | AC-010, AC-011 (worst-case report through the real ingest middleware; old and new shapes; wrong-type characterization) |

## Deviations from ADD

1. As the impl report says: `patch_actions` is `[]` on every host today because `agentSends` is false for all three actions (AD-010 derives it from helper versions only). This is stricter than the ADD and safe. The server rule "present without the action means old helper" will read every new agent as "old helper" until slice 6. Slice 6 must flip the entry and change `parseCapabilities` together.
2. dnf also reports `source` and `security`, a failed `--security` query sets `check_failed`, cleaning removes categories Cc, Cf, Zl, Zp: all are explained in the impl report and are within the sense of the ADD.
3. `helperCapabilities` is a second cache next to `extraRootFacts` (N2).
4. ADD AD-011 estimates 256 KB for held lists of 1,000 names of 128 characters; with JSON escaping the worst case is 768 KB per list (N3).

## Deviations from FRD

None found for the agent-side parts of AC-001 to 004, 010, 011, 052, 054, 074.

## Notes (non-blocking)

**N1 (Medium). Fixed after QA:** a failed dnf check keeps the rows it printed, next to `check_failed`, so the numbers shown today do not drop to zero. The readers of slice 4 already read `check_failed`. The finding as reported: dnf exit 1 with usable output, and a failed `--security` query, now give 0 pending and 0 security where the old agent gave the partial numbers. Today's readers do not read `check_failed`: the scoring finding "Pending security updates" passes, the fleet pending count is 0, auto-patch does not start. Until slice 4 and 5 show "Can't tell", an affected dnf host reads as up to date (apt hosts already did on a failed `apt list`). To reproduce: `TestCollectDNF_PD_AC003_QA_PartialOutputOfAFailedCheckIsNotReported`. Suggest: slice 4 makes scoring, fleet and auto-patch read `check_failed`, or the agent keeps the partial rows when exit is 1 and sets only the flag.

**N2 (Low).** The capability cache stores a failure for ten minutes, including one caused by a cancelled context at shutdown or a collect timeout, so `patch_actions` can read `[]` for up to ten minutes on a host whose helper is fine. A host with an extra updater starts the helper twice per window (impl report says once). Both harmless for slice 3 because no action is sent yet; matters from slice 6.

**N3 (Low).** Stated worst case understated. Measured 4.7 MB for `updates` alone, against "below 3.3 MB" in the impl report and 256 KB for held lists in the ADD. It fits the 6 MiB agent guard, which cannot shrink `updates` (it drops logs only) and sends anyway. The server accepts up to 25 MiB. With 1,000 rows of ordinary size the new fields add about 62 KB per report (the developer's measure). At the default 60-second poll that is 90 MB per day against the 1 GiB per-device daily telemetry quota; a hostile device could use 6.7 GiB per day against that quota (its own snapshots are then downsampled). Bounded, but ADD section 11 should state the figures.

**N4 (Low).** An apt stdout that is empty with exit 0 is read as zero updates, not as a failed check. A required `Listing...` first line would separate a cut pipe from a clean zero.

**N5 (Info).** Rows are capped at 1,000 (security first). `heldWithUpdate` and `/updates` tables for a host with more than 1,000 pending packages no longer see every name. Totals are still exact. A foreign-architecture package prints without its architecture, so a native and a foreign row of one name (for example `libc6` amd64 and i386) are two rows with the same name, counted twice in the total, as apt counts them. Slices 6 and 9 select by name; they must handle duplicate names.

**N6 (Info).** apt sets `last_check_time` even when `apt list` failed (dnf does not). The server must read `check_failed` before the time (AD-010 U5 before U4, as the table is ordered).

## Verdict Rationale

PASS WITH NOTES. All nine ACs in scope are covered on the agent side, the whole Windows suite (2,994 top-level tests) and the complete `./internal/agent` package on Linux with `-race` (805 s) are green, vet is clean on three platforms, every release target builds, and the parser reads real output of three apt versions as the design says. The two untested call sites in `Collect` and four limits that were pinned only by themselves are closed by QA tests, and every mutation of the new rules is killed by a named test except one equivalent mutant. The notes are for slices 4 to 6 and none changes slice 3.

## Action Required

None for slice 3. For the next slices: N1 (read `check_failed` in scoring, fleet, auto-patch), N2 (`helperCapabilities` before slice 6 sends any action), N3 (state figures in ADD section 11), and the server's U4 handling of a future `last_check_time`.

## Could not be tested

- No live host and no real `riot-agent` run (forbidden). `Collect` was exercised in a Debian container with fake commands for the five routed commands; the other probes (release upgrade, reboot) ran for real in the container.
- Real `dnf` output: no Fedora or RHEL image was tried. The dnf parser is covered with the developer's and QA's text only, and it was not run against real `dnf check-update` exit codes.
- `apt` with a non-English locale: the collector forces `LC_ALL=C`; QA did not install other locales.
- Real helper hang and replacement: tested by the seam (and the developer's 150 ms `capabilitiesAt` test), not with a real `riot-maintenance` binary on a real root-owned path.
- The `riot-agent doctor` output was read from the test, not run.
- The server ingest limits, the state rules and the web are slices 4 and 5; only the current server was used for mixed-version checks.
- A run of the CI job itself (GitHub Actions) was not possible.
