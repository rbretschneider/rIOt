# Implementation Report: PATCH-DASH-001 slice 9, Security only

Story ID: PATCH-DASH-001 (slice 9, ADD 12.1 row 9)
Engineer: Senior Dev Agent
Date: 2026-12-16
Branch: `feat/patch-dash-s9-security-only` (cut from `c89c546`), local commits only.
Detected stack: Go 1.24+ module `github.com/DesyncTheThird/rIOt` (chi, pgx, golang-migrate), React + TypeScript + Tailwind (Vite, vitest, Testing Library), GitHub Actions CI.

## Completed components

| Layer | Files | Notes |
|---|---|---|
| Shared models | `internal/models/os_update_params.go`, `patch_steps.go` (new), `telemetry.go` | `security_only` joins `OSUpdateModes`; new modes accept no reboot, extra-updater or budget key; step names; the marker `agent_security_only` |
| Plan library | `internal/maintenance/planbudget.go`, `planproto.go`, `plansupport.go` (new), `section.go` | Request version 4; record fields; budget math in one place; `ConfirmsInstall`, sanitising, bounded output |
| Worker | `internal/maintenance/planrun/worker.go`, `steps.go` (new package) | The only user of the library. `installed` is written in one place (`markInstalled`) from a `*VerifiedInstall` of the same open section |
| Helper | `cmd/riot-maintenance/main_linux.go` | `request-versions=1,2,3,4`; `security_only` goes to the worker, `check` keeps `PlanWorker` |
| Agent | `internal/agent/security_only.go` (new), `extra_updaters.go`, `patch_actions.go`, `commands.go`, `reboot_auth.go`, `command_lifecycle.go` | Closed params, refusals R1, R3, R4, R18, detached run, result mapping, recovery, marker |
| Server | `commands/service.go`, `updatesview/availability.go`, `handlers/patch_actions.go`, `handlers/commands.go`, `handlers/fleet.go` | Accepts exactly `{mode: security_only}`; names the old side; bulk patch refuses new modes. No query changed |
| Dashboard | `web/src/utils/patchActions.ts`, `components/updates/UpdateActions.tsx`, `components/docker/CommandProgress.tsx`, `api/demo-client.ts` | Security only button with dialog, blocked reason, Repair button, result kinds |
| CI and docs | `.github/workflows/ci.yml`, `README.md`, `CHANGELOG.md`, `docs/ops/os-maintenance.md` | Existing real-apt step extended; previous-helper step extended |

No new sudoers line, dependency or migration. Requests, records and commands of versions 1 to 3 are unchanged. `checkAutoPatch` still sends only `full` (test in the agent and server suites).

## Test summary (AC and conditions)

| AC / condition | Test files | Status |
|---|---|---|
| AC-031 (only security targets installed), AC-033 (none proven only when proven; left out named) | `planrun/worker_test.go`, `plan_s9_test.go`, `planrun/apt_fixture_linux_test.go` (real apt) | pass |
| AC-051/052 (refresh failure refuses, list times put back) | `planrun/worker_test.go`, real apt fixture | pass |
| AC-057, AC-060 to AC-064 (budget, record limits, outputs, result mapping, repair text) | `plan_s9_test.go`, `planrun/worker_test.go`, `internal/agent/security_only_test.go`, `UpdateActions.security.test.tsx` | pass |
| AC-070, AC-075 to AC-080 (stop or crash at every step, pins and families, single writer of installed, no retries or loops) | `planrun/worker_test.go` (kill at every scripted command), real apt fixture (stop at every real command), AST test of `markInstalled` | pass |
| AC-071 (previous helper) | `rollback_linux_test.go` new `PreviousHelperNeverSeesASecurityOnlyRecord`, run with the real v2.90.0 helper | see runs |
| AC-029, AC-035 (button, which side is old) | `handlers/security_only_test.go`, `updatesview/availability_test.go`, web tests | pass |
| Guards (nothing but the worker uses the library; v5 and `packages` refused) | `plan_unwired_test.go`, `plan_unwired_linux_test.go` | pass |

## Bounds (all from `planbudget.go`)

- Time: before the download 13:00 (14:30 with pins; ADD limit 14:45); after the install 3:15; the run ends by itself at 33:55 and is stopped at 33:45, under the 35:00 unit limit; install reserve 15 min; the post-run refresh needs at least 7 min.
- Packages: 110 = min(500, 600 x 35 / (2 x 95)).
- Apt commands: 7, 8 or 9; no retries, no loops.
- Output: 24 KiB (quiet), 64 KiB (other). Record: 192 KiB (quiet), 1 MiB (other). Left-out names: 100; plan items: 500; difference: 100.
- Temp files: only the store's existing `.record-*` files, removed as before. Locks are open file description locks and are free after any exit.

## Version mixes

New agent + old helper: R3 helper too old (or R2 for an empty list). Old agent + new helper: the agent sends nothing new; the server reads no marker and says "agent too old". New server + old agent: same. Old server + new agent: ignores the new fields. Old helper after a rollback: v2.90.0 never sees a plan record (it has no such directory), proven by the previous-helper test. v2.91.0 has the directory and reads it strictly, so it refuses Check now beside a Security only record until root deletes the records; Patch everything keeps working (fix round 1, S9-05).

## Deviations from the ADD (architect review)

1. Record fields `Step` and `LeftOutNames` are added to the plan record (ADD 5.3 has no step field); the step comes from fields only. The Go field is `LeftOutCount` (json `left_out`) to avoid a name clash with the library type.
2. The marker `agent_security_only` in `patch_actions`, added only when the helper answered with a non-empty list; it is never an action. Needed to tell which side is old (R2 against R3).
3. `Verify` is skipped for an install that timed out or was interrupted, to keep the 33:45 budget; the result is then `install_failed` (the install step did not end well), never `installed` and never `verify_failed`. A run whose verify ran and failed is `verify_failed`.
4. After an agent or service stop, no apt command is started.
5. `CommandProgress` (shared) got an optional `renderResult` prop.
6. The `limit*` constants moved from `section.go` to `planbudget.go`.
7. CHANGED in fix round 1 (S9-04): the in-flight marker records the mode. A Security only marker is recovered only from the plan store; a marker without a mode looks in both stores once more before it reports. The old recovery path is never used for a Security only command.

## Existing assertions changed, and why

- `plan_unwired_test.go`: exemption for the `planrun` directory only; v4 is no longer refused by the old parser test but v5 and `packages` are (new tests); the library file list includes `plansupport.go`.
- `planproto_review_test.go` AC-043: version 4 with `security_only` is accepted, version 4 with `check` is refused.
- `os_update_params_test.go` (models and handlers), `telemetry_patchdash_qa_test.go`: the mode list and the known actions (4) include the new entries.
- `availability_test.go` AC-035: a non-empty list without the marker is "agent too old" (was helper).
- Agent tests (`patch_actions_*`, `safety_ex7_test.go`): listings include `security_only` or the marker; the sudo call-site name changed, the count did not.
- `main_extra_linux_test.go`, `main_plan_linux_test.go`, `plan_unwired_linux_test.go`: capabilities line `1,2,3,4`.

## Test runs

- Windows `go test -count=1 ./...`: all packages ok.
- `go vet ./...` for linux amd64, linux arm64, darwin arm64, and linux amd64 with `-tags aptfixture`: clean.
- Linux `-race -count=1 -timeout 40m` for `./internal/maintenance/...`, `./cmd/riot-maintenance/...`, `./internal/agent/...` in golang:1.26 (linux/amd64): as root all ok (maintenance 201 s, agent 696 s); as uid 1000 all ok (agent 624 s).
- Real apt, new worker fixtures (`planrun.test`, tag `aptfixture`): 6 of 6 passed, 0 skipped, on bookworm (apt 2.6) and trixie (apt 3.0). That includes a stop before every one of the real apt commands of a run, each followed by dpkg audit, `apt-get check`, an empty dpkg journal and free locks.
- Previous helper (real v2.90.0 binary): `FullHistoryThreeOldRuns`, `PreviousHelperNeverSeesARealCheckRecord`, the new `PreviousHelperNeverSeesASecurityOnlyRecord` and the hold grace test passed.
- Web: `tsc` clean, vitest all passed (13 new tests in `UpdateActions.security.test.tsx`), `npm run build` ok.
- Slice 8 real-apt library fixtures (`maintenance.test`): on bookworm the run hit the 24 minute test timeout on this Docker Desktop machine after 14 passes and the two expected skips, with no failure; the log was not a defect of the code. A rerun on trixie with a 110 minute limit was stopped by hand after 8 passes and no failure (about 30 minutes in); the slice 8 fixtures are therefore not proven on trixie on this machine and rely on CI. CI runs these in its existing step unchanged by the slice apart from the added worker binary.
- PostgreSQL tests: not run, no query changed. Installer fixtures: not run, `scripts/` unchanged.

## Notes for QA

- Probe: a host with a held or pinned member of a family; a refresh that fails halfway; a stop of the agent or `riot-maintenance` mid-install (check `dpkg --audit`, locks, `running.json`).
- The first run after `install.sh` is the first time root installs from its own plan: watch it on one host before the fleet.
- Not provable here: a real kernel package install, real network mirrors, an actual systemd stop at 35 min.

## Fix round 1

Cause: QA verdict FAIL on the texts (`docs/qa/PATCH-DASH-001-s9-qa-report.md`, section 12) and the security review APPROVED WITH CONDITIONS (`docs/security/PATCH-DASH-001-s9-code-review.md`, S9-01 to S9-13, conditions C35 to C39). Commits are `[PATCH-DASH-001] fix:`, `test:` and `docs:` on top of the merge of main.

### QA defects

| Item | Change | Test |
|---|---|---|
| DEF-1 nothing to do | "Nothing to do. No security updates are available." only when proven; "...for the packages that could be compared." for rebuilt Pi packages | `TestRun_PD_AC033_QADefect_ProvenNoneReadsNothingToDo`, fixture `TestApt_PD_AC033_AfterTheInstallNothingIsLeftAndNoneIsProven` |
| DEF-2 left out, way out | "M security updates were not installed. Use Patch everything." (held: "They are held on this host."); with M = 0 and a dropped list: "A security list was not counted, so there may be more security updates. Use Patch everything." | `TestRun_PD_AC077_QADefect_LeftOutResultsSayHowToInstallThem`, `TestRun_PD_AC077_ADD65_HeldUpdatesAreHeldOnThisHost` |
| DEF-3 version lines | "name old -> new", ten, then "and N more" | `TestRun_PD_AC029_QADefect_InstalledResultListsVersionChanges`, `TestRun_PD_AC029_DEF3_MoreThanTenChangesEndWithAndNMore` |
| DEF-4 sources line, key sentence, reason for "not counted" | "Security lists from: SRC (KEY)." from `SecurityLists.Sources()`; the key sentence; "Not counted as security: SRC (reason)." | `TestRun_PD_AC033_QADefect_ResultNamesTheSecurityListSources`, `TestResultText_PD_AC033_ADD65_DroppedListAndSourceLines` |
| DEF-5 R11 | `models.RefusalMessageSecurityOnly`: "Nothing was installed. This also needs: X. Use Patch everything." (no "Select them too"); R13 appends the bounded reason | `TestRun_PD_AC045_QADefect_SecurityOnlyR11DoesNotTellToSelect`, the R13 prefix test in `worker_qa_test.go` |
| DEF-6 family Detail, held member | the left-out text names the blocker in brackets ("zfs: zfs-dkms held"), also for a current held member | `TestRun_PD_AC075_QADefect_ACurrentHeldMemberIsNamed` |
| DEF-7 false claims in docs and report | ops doc, CHANGELOG, README and this report corrected (source/signature claim, "a kill puts the list times back", rollback claim, deviations 3 and 7) | review of the diff |

The six red tests of `worker_qa_defects_test.go` lost their `qadefects` build tag and run in the normal suite. Developer assertions on the old wording changed narrowly (`worker_test.go`, `worker_qa_test.go`).

### Security review

| Item | Change | Test |
|---|---|---|
| S9-01 + C35 | the install command of the new modes carries `-o Dpkg::Use-Pty=0` (`installFront` in `planargv.go`); argv golden, `planCommandAllowed` and the table note of the ops doc updated; v1/v2 argv unchanged (the `full` path keeps the issue, a separate story) | golden in `planargv_test.go`, `qa_plan_more_test.go`; real apt `TestApt_PD_AC076_C35_AStoppedInstallLeavesNoDpkgAliveAndRepairWorksAtOnce`. Without the option the same fixture fails ("dpkg 845 sleep 847" alive after the run returned), with it it passes on bookworm and trixie |
| S9-02 + C36 | a left-out item that a counted list offers is a security update not installed, with its reason (kept back by apt or held back by a pin, held, needs its family); never "not part of the security set" | `TestRun_PD_AC077_S902_AKeptBackSecurityUpdateIsNamedAsNotInstalled`; real apt `TestApt_PD_AC077_C36_APinnedSecurityUpdateIsNamedAsNotInstalled` |
| S9-03 + C37 | agent limit for a new-mode update is `PlanRunEndsByItself()` + 1 min = 34:55 (`newModeAgentHardMax`); an error of the wait for any non-check mode returns Detached and recovers from root's record, never a made-up result | `TestSecurityOnly_PD_AC063_S903_TheAgentWaitsLongerThanTheLongestRun` (ties the numbers), `TestSecurityOnly_PD_AC063_QA_ADeadlineHandsTheRunBackAsDetachedAndInventsNoResult` (replaces the old timeout-result test on purpose) |
| S9-04 + C38 (deviation 7 changed) | `inflightMarker.Mode` (additive, `omitempty`); a security_only marker is recovered from the plan store only; a marker without a mode looks in both stores once more | `TestRecoverInterruptedCommands_PD_AC051_S904_*` (three tests), `TestMarkerMode_PD_AC051_S904_OnlyNewModesAreRecorded` |
| S9-05 + C39 | no change to v2.91.0 is possible, so documented: ops doc "Going back a release", CHANGELOG and README name the effect on Check now and the one root step; CI pins v2.91.0 as well (v2.90.0 kept, both counted so that a renamed test cannot go green by matching nothing) | `TestRollback_PD_AC071_V291AfterASecurityOnlyRecordPatchEverythingWorksAndCheckNowNeedsTheDocumentedStep` (real v2.91.0 binary: announces 1,2,3; Patch everything works; Check now refused with "unknown field" and the directory unchanged; works after the documented step) |
| S9-06 | the stopped-before-install text says nothing about marks; the text after an install started names them | `TestRun_PD_AC077_S906_AStopBeforeTheInstallSaysNothingAboutMarks`, `TestRun_PD_AC076_QA_*` stop tests |
| S9-07, S9-08 | the sources line, key sentence and version changes (as DEF-3 and DEF-4) | `TestResultText_PD_AC033_ADD65_DroppedListAndSourceLines`, `TestRun_PD_AC029_DEF3_MoreThanTenChangesEndWithAndNMore` |
| S9-09 | `execute` order: result, close section, refresh, then the record is final | same test |
| S9-10 | `now()` keeps the monotonic reading; only record timestamps are converted to UTC | `TestRun_PD_AC070_S910_TheRunClockKeepsTheMonotonicReading` |
| S9-11 | one deadline per step: the early reads share `limitState`, the list reads `limitList` (R13 "the lists were not read in time"); the 14:45 ceiling stays true | `TestRun_PD_AC070_S911_TheEarlyReadsShareOneDeadline`, the budget table test |
| S9-12 | marks sentence on failed texts, install-could-not-start text, R13 detail in the Summary, dialogs name the host, a result is styled by status and step, advice after a killed run is Repair | `TestSecurityOnly_PD_AC063_S912_TheAdviceAfterAKilledRunIsRepair`, three tests in `UpdateActions.security.test.tsx` |
| S9-13 | comments of `patch_steps.go`, `security_only.go` and the docs sentences of ADD 12.4 rule 27 corrected or added to the ops doc | review of the diff |

The tests of the Security only worker, agent and web changes were renamed to the FRD numbering (AC-029 results, AC-033 none proven, AC-040 refresh failure, AC-049 plan differs, AC-051 restart, AC-054 plain text, AC-068 closed parameters, AC-070 time, AC-071 previous helper, AC-075 family, AC-076 interrupted run, AC-077 first line). The bracket tags inside messages of older tests were not changed.

### Found while running the fixtures

The real-apt fixture host `failMarksHost` (QA file `apt_fixture_qa_linux_test.go`) returned without running the apt-mark command and so never closed the lock descriptors that the section had duplicated for it; the test process kept the dpkg lock and every later fixture failed in its set-up. The double now closes the descriptors. This is a test fix only: the shipping host (`cmd/riot-maintenance`) closes them after each command.

### Deviation list after fix round 1

Deviations 1 to 6 as before. Deviation 3: the result for a cut install is `install_failed`, not `verify_failed`. Deviation 7: changed (see S9-04). New: the install command of the new modes has an extra option (S9-01, decided by the architect); the previous-helper CI step now runs two releases.

### Not done

- The `full` path keeps the pty problem of S9-01 (rule 7 of the ADD forbids changing the v1/v2 argv); it is for a separate story.
- Slice 8 library fixtures were not run here (GitHub ran them green).

### Test runs of fix round 1

- Windows `go test -count=1 ./...`: all packages ok. `go vet ./...` for linux amd64, linux arm64, darwin arm64 and linux amd64 with `-tags aptfixture`: clean.
- Linux `-race -count=1 -timeout 40m` in golang:1.26 (linux/amd64) for `./internal/maintenance/...`, `./cmd/riot-maintenance/...`, `./internal/agent/...`, `./internal/models/...`: as root all ok (maintenance 203 s, agent 677 s); as uid 1000 all ok (agent 605 s).
- Real apt, `planrun.test` with `-tags aptfixture`: 12 of 12 passed on bookworm (apt 2.6) and on trixie (apt 3.0), including C35 and C36 and the stop at every command.
- Previous helper, real binaries built from the tags: v2.90.0 (4 tests) and v2.91.0 (the new rollback test) passed in debian:bookworm-slim. CI runs both and counts the passes.
- Web: `tsc` clean, vitest 152 files and 2694 tests passed, `npm run build` ok.
- Not run: slice 8 library fixtures (GitHub ran them green), PostgreSQL tests (no query changed).

## Fix round 2

Cause: QA round 2 FAIL on one Major (DEF-8) and the second security pass APPROVED with three LOW items (S9-14 to S9-16). Commits are `[PATCH-DASH-001] fix:`, `test:` and `docs:` on top of 5ce472a.

| Item | Change | Test |
|---|---|---|
| DEF-8 (Major) | `verifyFailedSummary(verr, plan)` in `planrun/steps.go`: "Failed: the result differs from the plan: NAMES. Use Repair package state." (names bounded by `models.ListNames`, ten then "and N more"); a check that did not finish: "Failed: the packages were installed, but the check afterwards did not finish. Use Repair package state." plus "Installed: name old -> new, ..." or "rIOt could not read what was installed."; a check that ran and failed with no name says the package state is not sound. The library tells the cases apart through the new field `InstallDifference.CheckUnfinished` (set when the check could not start, timed out or was interrupted) | QA's two tests, now normal (`worker_qa_defects2_test.go`, tag dropped): `TestRun_PD_AC049_QADefect_ADifferenceFromThePlanIsNamedInTheResultText`, `..._ACheckThatDoesNotFinishNamesWhatWasInstalled`; new `TestVerifyFailedSummary_PD_AC049_*` (four tests: names and bound, unfinished check lists changes, unreadable state, failed check is not "did not finish") |
| DEF-9 | `whitespace-pre-line` on the result paragraphs of `UpdateActions.tsx` (success, notice, repair line) and on the default alert of `CommandProgress.tsx`. Only line breaks change; `pre-line` still collapses spaces, so other users of `CommandProgress` look the same unless a result already contained a newline | three vitest tests in `UpdateActions.security.test.tsx` ("a result of several lines keeps its line breaks") |
| S9-16 / N-1 | the C35 fixture stops the run when the postinst has written a marker file (bounded wait of 60 s, then it fails), and recovery runs the helper's own repair steps (`dpkg --configure -a`, audit, `apt-get check`, and if one fails `apt-get --fix-broken install`, configure, the same proof) | `TestApt_PD_AC076_C35_AStoppedInstallLeavesNoDpkgAliveAndRepairWorksAtOnce`: 10 of 10 on bookworm and 10 of 10 on trixie in a row (`-test.count=10`) |
| S9-12 remainder | an install that the runner marked interrupted without a timeout reads "Failed: the install was stopped before it ended, because a process of the install was still running when apt had finished. Packages may be partly installed. Use Repair package state, then Check now." (`installStoppedSummary`); a timeout keeps "did not finish in time" | `TestRun_PD_AC076_S912_AnInterruptWithoutATimeoutDoesNotSayItRanOutOfTime` |
| S9-15 | the documented rollback is a numbered root procedure: 1. `systemctl is-active riot-maintenance` must print `inactive`; 2. if the last Security only run did not finish, run Patch everything or Repair package state first; 3. `sudo find /var/lib/riot-maintenance-plan -maxdepth 1 -type f -name '*.json' ! -name running.json -exec grep -q '^{"version":4,' {} \; -delete`. It keeps `running.json`, the Check now records (version 3) and the run-limit history. Ops doc, CHANGELOG and README print it; no script or binary | `TestRollback_PD_AC071_V291AfterASecurityOnlyRecordPatchEverythingWorksAndCheckNowNeedsTheDocumentedStep` now runs exactly that command (without sudo) after Patch everything, checks that the Check now record stays and the Security only record is gone, and that Check now works; `TestRollback_PD_AC071_TheDocumentedStepIsTheOneTheTestRuns` keeps the three documents and the test the same. Steps 1 and 2 are checks on a real host; the container has no systemd |
| S9-14 | `observePlanFrom`: when the agent's own limit (34:55) ends the wait of an installing mode and the agent is not stopping, it looks on with a context of `detachedObserveGrace` = 2 min: the record is reported, or an idle unit without a record gives the "ended without a validated terminal result ... Repair package state" result, and the host key is freed by the normal path. Only if nothing happens in that time is the command handed back as detached (the next start of the agent recovers it, as before). Bound: 34:55 + 2:00 = 36:55 from the command start; the unit's end is 35:00 plus 90 s to stop = 36:30; the server's deadline is 40:00. A stop of the agent ends the look at once. Check now is unchanged | `TestSecurityOnly_PD_AC051_S914_ARecordThatAppearsAfterTheLimitIsReported`, `..._AnIdleUnitWithoutARecordEndsTheCommandAfterTheLimit`, `..._TheLookAfterTheLimitIsBounded` (ties the numbers, then runs a unit that never answers with a short grace and expects Detached) |

### Cheap items

- "They are held on this host." is now the only sentence for held updates, singular or plural, as in ADD 6.5: `TestRun_PD_AC077_ADD65_OneHeldUpdateUsesTheSentenceOfTheAdd`. The left-out reason reads `kernel/GPU`, as in the ADD example (the family label keeps its own wording; ADD has the example "ZFS: zfsutils-linux (zfs-dkms is held)", and was not followed there).
- Test names renamed to the FRD numbering where the mapping is clear: agent `S903` to AC-070, `S912` and QA `AC064` to AC-076, QA `AC063` (three tests) to AC-051. Not renamed because the FRD has no clear match: QA `TestRun_PD_AC057_QA_LeftOutNamesStopAtOneHundred...`, `TestRun_PD_AC060_QA_OnlyPlainNamesReachAptAfterTheVerb`, `TestRun_PD_AC079_QA_AProofConfirmsOnlyWhileItsSectionIsOpen`. The bracket tags inside older tests are unchanged.
- Surviving mutation R8 (sources line without a key): `TestResultText_PD_AC033_ASourcesLineWithoutAKey`. S19 (marks sentence on failed texts through the worker): not added. The scripted world has no `extended_states` file, so the worker cannot be made to report failed marks on a failed run there; the real-apt fixture `TestApt_PD_AC029_QA_AFailedMarkRestoreStaysInstalledAndSaysSo` covers the sentence on the installed path, and the failed paths build their text with the same `marksSentence(facts)`.

### Test runs of fix round 2

- Windows `go test -count=1 ./...`: all packages ok. `go vet ./...` for linux amd64, linux arm64, darwin arm64 and linux amd64 with `-tags aptfixture`: clean.
- Linux `-race -count=1 -timeout 40m` in golang:1.26 (linux/amd64) for `./internal/maintenance/...`, `./cmd/riot-maintenance/...`, `./internal/agent/...`, `./internal/models/...`: as root all ok (maintenance 191 s, agent 663 s); as uid 1000 all ok (agent 637 s). In the uid 1000 run `TestGROWTH_AC056_NewestThousandLinesBoundedRead` in `internal/agent/collectors` failed once ("strconv.Atoi: parsing 2026-01-02T03:04:05.0022", a Docker log test; no file of that package was touched); the package passed on an immediate rerun as uid 1000 (85 s) and in the root run.
- Real apt, `planrun.test` with `-tags aptfixture`: 12 of 12 on bookworm and 12 of 12 on trixie. C35 alone, ten runs in a row (`-test.count=10`): 10 of 10 on bookworm and 10 of 10 on trixie.
- Previous helper from the real tags in debian:bookworm-slim: v2.90.0 4 of 4, v2.91.0 1 of 1 (the test now runs the documented step).
- Web: `tsc` clean, vitest 152 files and 2697 tests passed, `npm run build` ok.
- Not run: slice 8 library fixtures, PostgreSQL tests.

## Fix round 3

Cause: QA round 3 FAIL on DEF-10 only.

- **DEF-10:** the documented rollback step no longer has `! -name running.json`. Step 1 (`systemctl is-active riot-maintenance` prints `inactive`) is what makes deleting it safe, and the grep still limits the deletion to files that start with the version 4 bytes. So the step removes the finished Security only records and the `running.json` of an unfinished Security only run, and keeps the Check now records (a `running.json` of version 3 as well) and the run-limit history. Step 2 now says that Patch everything or Repair settles the package state and that step 3 then clears the unfinished marker; the docs say the step may only be run with the unit inactive. The ops doc, README, CHANGELOG and `documentedStep` in `rollback_v291_linux_test.go` carry the identical command (`TestRollback_PD_AC071_TheDocumentedStepIsTheOneTheTestRuns` keeps them equal).
- **Fixtures and tests:** the v2.91.0 rollback fixture now adds the Check now record before the unfinished Security only run and so really keeps a version 4 `running.json`; it asserts that the step removes it and that Check now works afterwards (`TestRollback_PD_AC071_V291AfterASecurityOnlyRecord...`). QA's red test lost its tag and was renamed with its file: `rollback_qa_unfinished_linux_test.go`, `TestRollback_PD_AC071_QA_AnUnfinishedRunIsSettledByTheDocumentedSteps`. In `rollback_qa_step_linux_test.go` the step test is now `..._TheDocumentedStepRemovesAVersion4RunningJsonAndKeepsCheckRecordsAndTheRunLimitHistory` and a new `..._TheDocumentedStepKeepsAVersion3RunningJson` was added.
- **N-2:** the C35 fixture measures its time bound from the cancel (`cancelledAt`), not over the whole `worker.Run`; the bound is 15 s after the cancel (the script sleeps 25 s).
- QA's AC057, AC060 and AC079 tests were left as they are: the FRD mapping is not clear. The CI step for v2.91.0 also runs QA's rollback tests now.

### Test runs of fix round 3

- Windows `go test -count=1 ./...`: all packages ok.
- Linux `-race -count=1` in golang:1.26 as root for `./internal/maintenance/...` and `./cmd/riot-maintenance/...`: all ok (maintenance 117 s). This includes `TestRollback_PD_AC071_TheDocumentedStepIsTheOneTheTestRuns`, which found the repository files and passed.
- Previous helper from the real tags in debian:bookworm-slim: v2.90.0 4 of 4; v2.91.0 4 of 4 (the v2.91.0 rollback test and QA's three step and unfinished-run tests, run with the real v2.91.0 binary). The CI step for v2.91.0 now runs `^(TestRollback_PD_AC071_V291|TestRollback_PD_AC071_QA_)` and expects 4 passes (`bash -n` checked, not run on GitHub).
- Real apt, `planrun.test` with `-tags aptfixture`: 12 of 12 on bookworm and on trixie. C35 alone, ten in a row: 10 of 10 on bookworm and 10 of 10 on trixie.
- Not run again this round (nothing in them changed): web, the agent package, vet matrix.
