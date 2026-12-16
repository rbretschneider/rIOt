# Implementation Report: PATCH-DASH-001 slice 8, plan library

Story: PATCH-DASH-001, slice 8 (library part: AD-002, AD-003, AD-004, AD-013; SEC-001, SEC-002, SEC-003, SEC-012, SEC-015, SEC-016, SEC-020, SEC-022; C1 to C7, C15 to C18, C22, C24). Engineer: Senior Dev Agent. Date: 2026-12-15.
Stack: Go 1.24 module (`go.mod`), `golang.org/x/sys` (already a dependency), tests with `go test`, real apt in `debian:bookworm-slim` (apt 2.6.2) and `debian:trixie-slim` (apt 3.0.4). No new dependency.

**Nothing is wired in.** No new request version, mode or capability line. `TestUnwired_PD_S8_*` fail if code that existed before this slice refers to any name the slice added, if a request version 3 to 5 or a new mode is accepted, if `CommandAllowed` or `HoldCommandAllowed` accepts a new command, or if `--capabilities` changes. The mutation check (one added reference in `worker.go`) made the first of them fail.

## Completed components

| File | Action | Notes |
|---|---|---|
| `internal/maintenance/aptplan.go` | create | Refusal type and codes R6, R8 to R17; name, architecture, version and token grammars; parser of F and P (strict line grammar, last `)` closes the version group, trailing `[..]` groups, `Remv`, `Conf`, summary line, kept-back block); proof of "current"; `Resolve` (old version must equal dpkg's, arch change only to or from `all`); `CheckFullPlan` (R12); `CompareProof` (R11, R12, R16); `VerifyInstalled`; target builders `CheckSelectionEarly`, `SelectedTarget`, `SecurityTarget` |
| `internal/maintenance/aptstate.go` | create | `dpkg-query` state (holds from `db:Status-Want`), `StateRefusal`, `JournalRefusal`, `extended_states` (all-packages-under-native-arch rule), `MarksToRestore`, `MarkDifferences` |
| `internal/maintenance/families.go` | create | Closed family table rows 1 to 9 plus DKMS stems; `EvaluateFamily` with both completeness rules and the ZFS kernel rule |
| `internal/maintenance/aptindex.go` | create | os-release, archive table (Debian, Ubuntu), `apt-get indextargets` parser, key rule, `IndexReader` (streaming, only three fields, only wanted names), left-out count |
| `internal/maintenance/planargv.go` | create | Every fixed argument list and `PlanCommandAllowed` (rebuild and compare) |
| `internal/maintenance/aptlock_linux.go`, `aptlock_other.go` | create | Three OFD locks, all or nothing, 1 s poll, 120 s wait, never released explicitly, cache directories created with 0755 |
| `internal/maintenance/reader_linux.go`, `reader_other.go` | create | `RunPlanCommand` (own stdout and stderr caps, timeout, grace, closes the lock duplicates itself), `ReadAutoMarks`, `ReadOSRelease` |
| `internal/maintenance/dpkgjournal_linux.go`, `dpkgjournal_other.go` | create | Journal directory read without following links; never writes |
| `internal/agent/collectors/kernelreboot.go` | modify | Exported `CompareDebVersion` (thin wrapper), as ADD section 4 says. File keeps its CRLF endings |
| `CHANGELOG.md` | modify | Unreleased entry |
| tests, testdata | create | See below. `internal/maintenance/testdata/apt/` holds recorded real apt output, trimmed; `record.sh` there reproduces it |

## Acceptance criteria to test

| AC | Tests |
|---|---|
| AC-029 | `TestApt_PD_AC029_Amd64ToAllIsInstalled`, `TestResolve_PD_AC029_ArchitectureChangeToAllIsAnUpgrade`, `TestSimulation_PD_AC050_RecordedFullPlan` |
| AC-033 | `TestOSRelease_PD_AC033_Parse`, `TestArchive_PD_AC033_ClosedTable`, `TestIndexTargets_PD_AC033_*`, `TestKeyRule_PD_AC033_*`, `TestListFile_PD_AC033_OnlyDirectChildren`, `TestIndexReader_PD_AC033_*`, `TestApt_PD_AC033_SecurityIndexesAndSignedBy`, `FuzzIndexTargets_PD_AC033`, `FuzzIndexReader_PD_AC033`, `FuzzOSRelease_PD_AC033` |
| AC-034 | `TestLeftOut_PD_AC034_*`, `TestOffers_PD_AC034_*`, `TestSources_PD_AC034_Labels` |
| AC-036, AC-042, AC-044 | `TestSelection_PD_AC036_NameCoversEveryInstance`, `TestGrammar_PD_AC042_*`, `FuzzPackageToken_PD_AC042`, `TestSelection_PD_AC042_UnknownNameNeverBecomesAToken`, `TestSelection_PD_AC044_*` |
| AC-045, AC-046, AC-047 | `TestTarget_PD_AC045_*`, `TestApt_PD_AC045_NeedsOtherPackagesIsR11`, `TestSimulation_PD_AC047_*`, `TestTarget_PD_AC047_*`, `TestApt_PD_AC047_RemovalInFullPlanIsR12` |
| AC-049 | `TestVerify_PD_AC049_DifferenceMustEqualTarget`, `TestApt_PD_AC060_SelectedPlanInstallsExactlyTheTarget` |
| AC-050 | `TestSimulation_PD_AC050_*`, `TestResolve_PD_AC050_DoubtRefuses`, `TestVersionGrammar_PD_AC050_Strict`, `TestState_PD_AC050_*`, `TestExtendedStates_PD_AC050_StrictGrammar`, `TestReader_PD_AC050_*`, `FuzzSimulationLine_PD_AC050`, `FuzzSimulationOutput_PD_AC050`, `FuzzDpkgQuery_PD_AC050`, `FuzzExtendedStates_PD_AC050`, `TestApt_PD_AC050_UnmetDependencyIsR14`, `TestApt_PD_AC050_NewMessageStyleUnmetIsR14` |
| AC-060 | `TestPlanArgv_PD_AC060_*`, `TestReader_PD_AC060_*`, `TestApt_PD_AC060_PinnedOutRepoNeverInstalled`, `TestApt_PD_AC060_SelectedPlanInstallsExactlyTheTarget` |
| AC-061 | `TestLock_PD_AC061_*` (12 tests), `TestApt_PD_AC061_OutsideAptBlockedDuringRun`, `TestApt_PD_AC061_LockWaitLimitRefuses`, `TestApt_PD_AC061_CacheDirModeAndSandbox` |
| AC-062 | `TestApt_PD_AC062_AlreadyUpgradedAdmitsNoNewPackage`, `TestApt_PD_AC062_UnknownNameIsNotAPattern` |
| AC-063, AC-064 | `TestFamilies_PD_AC063_*`, `TestApt_PD_AC063_PartRefusedCompleteInstalled`, `TestApt_PD_AC064_IncompleteFamilyLeftOut`, `TestClassify_PD_AC063_*` (package `collectors`) |
| AC-075 | `TestSimulation_PD_AC050_ProofOfRecordedOutput`, `TestSimulation_PD_AC075_ProofTable`, `TestFamilies_PD_AC075_*`, `TestApt_PD_AC075_*` |
| AC-076 | `TestState_PD_AC076_*`, `TestDpkgJournal_PD_AC076_*`, `TestApt_PD_AC076_JournalPresentRefuses`, `TestApt_PD_AC076_HalfConfiguredPackageIsR14` |

## Condition to test

| Condition | Test |
|---|---|
| C1 pinned-out repository | A `TestApt_PD_AC060_PinnedOutRepoNeverInstalled` (own label, copied label) |
| C2 no `=` in any argument list | G `TestPlanArgv_PD_AC060_NoVersionOperand`, `TestPlanArgv_PD_AC060_TokensComeAfterDoubleDash`, `TestPlanArgv_PD_AC060_CommandAllowedIsEqualityWithTheRebuiltList`, fuzz `FuzzPackageToken_PD_AC042` |
| C3 outside apt blocked | A `TestApt_PD_AC061_OutsideAptBlockedDuringRun` (apt-get install, upgrade, update and dpkg --configure all refused while the locks are held) |
| C4 lock wait limit | A `TestApt_PD_AC061_LockWaitLimitRefuses`; L `TestLock_PD_AC061_LockWaitLimitRefuses`, `..._ClockThatStandsStillStillEnds`, `..._AllOrNothing` |
| C5 second lines | A `TestApt_PD_AC062_AlreadyUpgradedAdmitsNoNewPackage`, `TestApt_PD_AC062_UnknownNameIsNotAPattern` |
| C6 families | G `TestFamilies_PD_AC063_Table`; A `TestApt_PD_AC063_PartRefusedCompleteInstalled` (shim and grub pair, unrelated held package), `TestApt_PD_AC064_IncompleteFamilyLeftOut` |
| C7 class names kept | G `TestClassify_PD_AC063_FamilyNamesKeepTheirClass` (package `collectors`; also pins both class strings and the exported comparison) |
| C15 hostile lines, amd64 to all | G `FuzzSimulationLine_PD_AC050`, `TestSimulation_PD_AC050_AcceptedLineForms`, `..._RefusedLineForms`; A `TestApt_PD_AC029_Amd64ToAllIsInstalled` |
| C16 Signed-By | A (trixie) `TestApt_PD_AC033_ForeignSignedByIsNotSecurity`, `TestApt_PD_AC033_MissingSignedByLosesToProvenIndex`. Skipped on bookworm, where apt does not print the key (C23 covers that release in slice 9) |
| C17 proof of current members | G `TestFamilies_PD_AC075_UnprovenMemberIsIncomplete`, `TestSimulation_PD_AC075_ProofTable`, `TestSimulation_PD_AC050_ProofOfRecordedOutput` (quiet 2 and Output-Version 30 recordings); A `TestApt_PD_AC075_HeldMemberRefusedAndNamed` (default and `quiet "2"`), `TestApt_PD_AC075_UnprovenMemberFromQuietHostRefuses` |
| C18 journal | A `TestApt_PD_AC076_JournalPresentRefuses`; G `TestDpkgJournal_PD_AC076_UnreadableIsBroken`, `TestDpkgJournal_PD_AC076_UnreadableOrUnsafeIsAnError`, `..._ReadsTheDirectoryAndNeverWrites`, `TestState_PD_AC076_RecordedJunkJournalAudit`. The third test of the ADD row (journal after the install) belongs to the worker, slice 9 |
| C22 cache directories | A `TestApt_PD_AC061_CacheDirModeAndSandbox`; L `TestLock_PD_AC061_TakesAllThreeAndCreatesTheCacheDirs` |
| C24 new message style | A (both releases) `TestApt_PD_AC050_NewMessageStyleUnmetIsR14`, `TestApt_PD_AC050_UnmetDependencyIsR14` (also with `Fix-Broken "true"`). The list-age half of C24 was slice 2 |
| Locks (AC-061 L row) | `TestLock_PD_AC061_InheritedDescriptorKeepsTheLockAfterTheParentCloses`, `..._ChildProcessKeepsTheLockWhileItLives`, `..._ChildKeepsTheLockWhenTheParentIsKilled` (a real process is killed with SIGKILL and its child keeps the locks), `..._AllOrNothing`, `..._UnsafeFilesAndDirectoriesAreR16`, `..._StructLayoutIsTheKernelsOnThisArchitecture` |
| Nothing wired | `TestUnwired_PD_S8_NothingThatExistedBeforeUsesTheLibrary`, `..._RequestVersionsAndModesAreUnchanged`, `..._OldCommandCheckRefusesEveryNewCommand`, `..._CapabilitiesLineIsUnchanged` |

C8 to C14 and C19 to C27 belong to other slices.

## Test results

Counts: this slice adds 138 test and fuzz functions (internal/maintenance 111, cmd/riot-maintenance 23, collectors 4), plus table cases and subtests. Suites were run on the final commit unless noted.

- Windows, before any change: `go test ./...` 31 packages ok (baseline). After: `go build ./...` ok, `go test -count=1 ./...` 31 packages ok, 0 failed.
- Linux container `golang:1.26`, root, `-race`, `--network none` (`riot_s8_race`): `internal/maintenance` ok 41.6 s, `cmd/riot-maintenance` ok 1.1 s, `cmd/riot-agent-apply` ok 3.0 s, `internal/agent/collectors` ok 85.9 s. 634 `--- PASS`, 0 `--- FAIL`, 4 `--- SKIP` (the lock helper process that is only a helper, the DietPi namespace test, a known-defect probe, a non-Linux test). The same four packages before the change: ok.
- `go vet` clean for `GOOS=linux` on amd64, arm64, arm and 386, over `internal/maintenance`, `cmd/riot-maintenance`, `cmd/riot-agent-apply`, `internal/agent/collectors`, and with `-tags aptfixture` over `cmd/riot-maintenance`; and on Windows over `internal/maintenance` and `collectors`.
- 32-bit ARM: the maintenance test binary built for `GOARCH=arm GOARM=7` ran under emulation (`--platform linux/arm/v7`, `uname -m` printed `armv7l`): all 15 `TestLock_*` and `TestDpkgJournal_*` tests pass, including the real-process lock test and the layout test (Flock_t size 32; start at 8, length at 16, pid at 24). The 386 layout (24 bytes) is checked by the guard and only compiled, not run.
- Fuzz, 35 s each, 16 workers, no finding: `FuzzPackageToken_PD_AC042`, `FuzzSimulationLine_PD_AC050`, `FuzzSimulationOutput_PD_AC050`, `FuzzDpkgQuery_PD_AC050`, `FuzzExtendedStates_PD_AC050`, `FuzzIndexTargets_PD_AC033`, `FuzzIndexReader_PD_AC033`, `FuzzOSRelease_PD_AC033`. Each also runs its seeds in every normal run.
- Real apt fixtures (`-tags aptfixture`, `RIOT_APT_FIXTURE=1`, `--network none`, root, `/.dockerenv`): bookworm (apt 2.6.2) and trixie (apt 3.0.4), all new `TestApt_PD_*` tests PASS on both, except the two Signed-By tests, which SKIP on bookworm by design and PASS on trixie. They were run in four batches because each takes about 100 s in the container on this machine; the library code and the tests of a batch did not change between the batch and the final commit, except these, which were re-run after the change: `TestApt_PD_C22_MarksAreRestoredAfterInstall`, `TestApt_PD_AC062_*`, `TestApt_PD_AC060_PinnedOutRepoNeverInstalled`, the unmet-dependency tests. The slice 2 fixtures (`TestApt_PD_AC067_*`) were not re-run: no code they use changed.
- Containers: `riot_s8_*`, all `--rm`. Image pull of `debian:bookworm-slim` for linux/arm/v7 was the only network use (no host data).

Raw output of each run is in the session scratch files; the numbers above are copied from them.

## Bounds

| What | Bound |
|---|---|
| Output of one plan command | stdout 4 MiB (`MaxSimulationBytes`), stderr 256 KiB; beyond that the stream is kept to the cap, marked cut, and every parser refuses a cut stream |
| Lines of F or P | 20,000 changes (`MaxPlanChanges`), one line 4,096 bytes, trailing groups 1,024 bytes; more refuses |
| Tokens in T and in an argument list | 500 (`MaxPlanTokens`); names in a selection 100 |
| `dpkg-query` output | 4 MiB, 100,000 installed packages |
| `extended_states` | 16 MiB, 200,000 entries |
| `apt-get indextargets` | 1 MiB, 2,000 stanzas, line 4,096 bytes |
| One package list through `apt-helper cat-file` | 256 MiB total, line 4,096 bytes; at most 64 offered versions per name; only installed names are kept; the list is streamed, never held |
| os-release | 16 KiB; sources named in a result 5, each 128 bytes |
| Any command | A timeout and a grace are required (`RunPlanCommand` refuses a command without both). Grace: 10 s for commands that change nothing, 90 s (`TerminationGrace`) for the install |
| Lock wait | 120 s in total, 1 s poll; also bounded by an attempt count, so a clock that stands still cannot make the loop endless |
| Files | Lock files, journal directory, `extended_states` and os-release are opened without following links, below root-owned parents that others cannot write; lock files must be regular, root-owned, one link, not writable by group or others |
| Loops | Every loop runs over a bounded input (the caps above) or the attempt count |

## Deviations from the ADD

1. **Refusal codes and groups live in `aptplan.go`**, not in `internal/models/patch_refusal.go`. That file belongs to slice 6 (models); the library needs the codes now and importing models would add a dependency that slice 6 has not built. The names follow the ADD (`refused_busy`, `refused_not_upgradable`, ...). Slice 6 can alias them.
2. **Held family member always blocks its family**, even if apt shows it current. The ADD's rule 2 says "proven current"; AD-013 also says held members are named first, and the task text says a held or kept-back member makes the family incomplete. Held packages do not appear in apt's "not upgraded" count reliably, so the stricter reading is the only one that cannot be wrong.
3. **"On this host" in the key rule is read as "among the stanzas that match the archive".** A host whose main archive names its key and whose security entry does not is a correct host (M8) and must not be refused. A stanza that does not match the archive never causes a drop.
4. **Archive row matching ignores a field the row leaves empty.** The Debian row names the codename and no suite; real Debian security stanzas carry `Suite: stable-security`. An earlier version of this code compared the empty suite and found no security archive on any Debian host; the recorded real apt output exposed it, and `TestArchive_PD_AC033_UbuntuRowIgnoresCodenameWhenItNamesASuite` pins it.
5. **apt 3's `APT::Output-Version=30` summary is not parsed.** Its summary is another text. With it, "current" cannot be proven, so a family needs every unmoved member to be proven and becomes incomplete (`ProofUnknown`). This is the conservative result; apt 2.6 ignores that setting and keeps the classic text. Plan lines of both styles parse, because the keyword is only taken when `Inst`, `Remv`, `Conf` or `Purg` is followed by a space or the line end (ov30 prints "Installing dependencies:").
6. **`StateRefusal` names unfinished packages before it reports `dpkg --audit`'s prose**, because the name is the more useful answer. Both are R14.
7. **Extra readers in `reader_linux.go`**: `ReadAutoMarks` (a missing `extended_states` is an empty set; any other fault is R16) and `ReadOSRelease` (falls back to `/usr/lib/os-release` because `/etc/os-release` is usually a link and links are not followed). Not named in the ADD; both are needed by the rules above and bounded as listed.
8. **`CheckSelectionEarly` is public** and lives in `aptplan.go`: the ADD names the early refusals in AD-005 but no function; slice 9/10 calls it before the refresh and again under the locks.
9. **Test data**: `internal/maintenance/testdata/apt/` (about 200 KB) with `record.sh`, and two apt fixture files in `cmd/riot-maintenance`. The existing CI step already runs `^TestApt_` for bookworm and trixie, so `.github/workflows/ci.yml` is **not** changed; it will run 22 more test functions of roughly 6 to 10 s each on a fast runner (about 100 s each here, which is slow disk).
10. `dpkg --add-architecture i386` and a `force-unsafe-io` dpkg setting are made by the fixture inside the disposable container and removed afterwards. The fixture needs i386 for the `Multi-Arch: same` pair.

## Findings the architect and the next slices should know

1. **`--trivial-only` is not a protection against T5 by itself.** The fixture shows it on both releases: with `plain-b` already current and `dep-user` needing the new package `newdep`, `install --trivial-only ... -- dep-user plain-b` exits 0 and installs `newdep` (test log line of `TestApt_PD_AC062_AlreadyUpgradedAdmitsNoNewPackage`). The ADD already says the locks and P carry the guarantee; the test therefore asserts the pipeline (R9 for the no-longer-upgradable name, R11 naming `newdep` for the other) and only logs the raw behaviour. Slice 9 must never run the install without P under the locks.
2. **apt 3.0 keeps the automatic mark of a package that `install` names; apt 2.6 turns it manual.** The fixture test (`TestApt_PD_C22_MarksAreRestoredAfterInstall`) takes the real result, and when it finds nothing to restore (trixie) it sets the manual mark by hand so the restore path runs on both releases. The comparison rule needs no change.
3. **A junk file in `/var/lib/dpkg/updates` makes `dpkg-query` itself fail.** With the state query read first the refusal would be R16 ("installed packages could not be read"), not R14. The fixture reads the journal first, which gives R14; the worker (slice 9) should do the same.
4. **`zfs-dkms` is class `kernel` (any `*-dkms` is), so it is never in T, so the ZFS family can never be selected whole.** A consequence of AD-013 rule 1 and `ClassifyPackage`, not of this code. Patch selected can therefore never move ZFS on a host that has `zfs-dkms`; Security only leaves it out and names it.
5. **The ADD says the helper sets `DPKG_FRONTEND_LOCKED`.** The real install under the held locks worked on both releases without it, so the library does not set it. If the worker's environment is meant to carry it, that is slice 9's `FixedEnvironment` change.
6. The plan-configuration fingerprint (AD-004 trap 9) is a worker concern (it needs the request and the stored plan) and is not in this slice.

## Notes for QA

- The lock tests need root and skip otherwise; run them in a container (`golang:1.26`, as root). `TestLockHelperProcess_PD_AC061` shows as skipped in a normal run: it is the helper process of `TestLock_PD_AC061_ChildKeepsTheLockWhenTheParentIsKilled`.
- The fixture names Debian-looking packages such as `zfs-dkms`, `zfsutils-linux`, `grub-fix`, `shim-fix`. They are synthetic and carry no real data.
- To probe by hand: `record.sh` in `internal/maintenance/testdata/apt/` reproduces the recordings in a disposable Debian container with no network.
- Worth probing: a plan line with a label that contains `)`, `[` or a comma (fuzz covers it); `Inst` lines in the order apt prints them (new dependency before its parent in P); a host with `APT::Get::Fix-Broken "true"` (covered); a package named like a regular expression (`sec.a`, covered).
- Test run times in the fixture are dominated by disk sync in the container; the tests have no timing assertion except the lock wait (about 2 s) and the lock-holding child (2 s and 4 s sleeps).

## After review and QA

Branch `feat/patch-dash-s8-plan-library`, commits `f928974` to `bc1aff4` (the code), and the report commit after it. The library is still wired to nothing. No new dependency, no sudo rule. `ci.yml` changed once, by the owner's order, for S8-22 only.

### Findings and conditions

"A" is a real-apt fixture; the last full run of all of them is in "Runs" (bookworm and trixie, `bc1aff4`).

| ID | Commit | Proof (tests) | Not proven |
|---|---|---|---|
| S8-01 (steps can be skipped), C28 | `3d699dc`, `bc1aff4` | `TestSection_PD_AC080_NoExportedWayToAnInstall`, `..._RemovalAndUnfinishedStopBothTargets`, `..._ForeignOrEmptyStepIsRefused`, `..._NoCommandWithoutLocks`, `..._EveryRunnerIsPrivate`, `TestSection_PD_AC045_ProofMustEqualTargetBeforeDownload`, `TestSection_PD_AC070_InstallNeedsTimeAndWorksOnce`, `TestUnwired_PD_S8_NothingThatExistedBeforeUsesAPrivateLibraryName` | The slice 9 worker does not exist yet |
| S8-02 (contradicting apt text), C29 | `5dea775` | `TestSimulation_PD_AC075_ContradictionsProveNothing` | |
| S8-03 (pinned member), C30 | `5dea775`, `3d699dc`, `d669d75` | G `TestPins_PD_AC075_NoEvidenceMeansIncomplete`, `TestFamilies_PD_AC075_QA_S8_03_PinnedMemberIsNotCurrent`, `TestSection_PD_AC075_PlanWithoutPinsRunsAtMostOncePerSection`, `..._NoPinsOnTheHostNeedsNoExtraPlan`; A `TestApt_PD_AC075_NoPinsOptionsSwitchOffEveryPin`, `..._PinnedMemberSelected`, `..._PinnedMemberSecurityOnly` (all three pin scenarios) | Only apt 2.6.2 and 3.0.4. Pins by origin or with a negative priority are not tested |
| S8-04 (list read only in part), C31 | `5dea775` | `TestIndexReader_PD_AC033_UnfinishedListIsR13`, `TestIndexReader_PD_AC033_QA_S8_04_PartialListIsNotComplete`, `TestReader_PD_AC033_QA_S8_04_FailedCommandDoesNotFinishTheList` | |
| S8-05 (one source switches off Security only), C32 | `5dea775`, `1c4dc34` | `TestIndexReader_PD_AC033_IncompleteOffersAreR13`, `TestApt_PD_AC033_TwoLineLabelElsewhere`; A (apt 3) `TestApt_PD_AC033_EmbeddedKeyElsewhere` | The embedded-key fixture skips on bookworm: apt 2.6 prints no embedded key |
| S8-06, S8-07, S8-08, S8-09, S8-10 (C33) | `5dea775` | `TestListFile_PD_AC033_PortAndPercent`, `TestArchive_PD_AC033_EmptyRowMatchesNothing`, `TestSimulation_PD_AC050_TextAfterPlanLinesRefuses`, `TestIndexReader_PD_AC033_OneBudgetForAllLists`, `TestTarget_PD_AC064_InstancesNotNames` | |
| S8-11 (moved apt directories), C34 | `34d472a`, `86c56a9`, `348b689`, `1c4dc34` | `TestAptConfig_PD_AC061_ResolvedDirectories`, `TestAptConfig_PD_AC061_MovedDirectoriesRefuse`, dumps in `testdata/apt/`; A `TestApt_PD_AC061_MovedAptDirectoriesRefuse`, `TestApt_PD_AC061_ForeignCacheParentIsNeverOpened` and `..._CounterTest` | A change of the configuration *during* a run is S8-16 below |
| S8-12 (small points) | `34d472a`, `348b689` | umask and lock-file race (`plan_mutants_linux_test.go`), `TestReader_PD_AC033_OSReleaseFallsBack`, `TestReader_PD_C22_QA_SafeReadsRefuseWritableAndOversizeFiles` | |
| QA8-D1, QA8-D2 | `5dea775` | `TestSimulation_PD_AC050_QA_QA8_D1_CarriageReturnHidesNothing`, `TestFamilies_PD_AC063_QA_QA8_D2_ZFSWaitsWhileKernelFamilyIsLeftOut` | |
| C17 | `5dea775` | `TestFamilies_PD_AC075_UnprovenMemberIsIncomplete`, `..._HeldMemberRefusedAndNamed`; A `TestApt_PD_AC075_HeldMemberRefusedAndNamed` | |
| **S8-13** empty values say "no security updates" | `bc1aff4` | `TestSection_PD_AC034_OnlyASecurityTargetCanProveNone`, `..._ASelectedTargetProvesNothingAboutSecurity` | |
| **S8-14** a locked command without lock descriptors | `bc1aff4` | `TestSection_PD_AC080_ALockedCommandNeedsThreeDescriptors`, `..._LinuxHostRefusesALockedCommandWithoutDescriptors` (Linux), `..._NoOtherHostIsDeclaredInTheModule` (scans the whole module) | A host written outside the module cannot be scanned |
| **S8-15** early check leaves out the journal | `bc1aff4` | `TestSection_PD_AC080_EarlyCheckReadsTheJournalFirst`, `..._LeavesR14ToTheLockedStepWhileTheLockIsBusy`; A `TestApt_PD_AC080_PackageLockProbeSeesAnotherHolder` | The probe takes the lock for an instant; a real unattended upgrade was not used |
| **S8-16** changed configuration during a run | `bc1aff4` | `TestSection_PD_AC049_FingerprintIsTakenBeforeTheDirectoryCheck`, `..._FingerprintCoversTheAptConfiguration` (apt.conf, apt.conf.d, sources, preferences) | |
| **S8-17** failed install returns a proof | `bc1aff4` | `TestSection_PD_AC049_AFailedInstallIsNeverVerified` (exit 100, and never started) | |
| **S8-18** limits after the install | `bc1aff4` | `TestSection_PD_AC070_EveryStepAfterTheInstallHasOneDeadline`, `..._WithinCapsTheLimitByTheStep` | The sum against the unit's 35:00 is slice 9's budget test |
| S8-19 look-alike source ends Security only in R13 | not changed | | **Left as designed**: a fault in a dropped list refuses (R13). Refusing is the safe side; the architect may accept it in AD-003 |
| **S8-20** the security archive is called "another source" | `bc1aff4` | `TestSources_PD_AC034_RealSitesNameTheirHost` (recorded real sites) | |
| **S8-21** slice 9 cannot reach the key sentence or the refresh | `bc1aff4` | `TestSection_PD_AC034_SecurityListsGiveTheKeySentence`, `TestSection_PD_AC040_RefreshListsIsAStepOfTheLibrary` | `RefreshLists` does not put the list times back after R15; that stays with slice 9 |
| **S8-22** CI loop hides a release | `58f8f09` | `ci.yml`: both releases always run, the step fails at the end, an unexpected skip or fewer than 20 passes fails it | The step was not run in GitHub Actions on this commit |

The collectors test that compared the function with itself is replaced (`TestCompareDebVersion_PD_AC063_MatchesDpkgOrder`, 32 pairs recorded with `dpkg --compare-versions`, both directions). The QA mutants were **not re-run** against the new tests.

### The open facts

1. **A default `apt-config dump` prints every name of the directory table**, on bookworm (apt 2.6.2) and trixie (apt 3.0.4), for the default, image (docker-clean) and DietPi-style configurations: `Dir`, `Dir::State`, `lists`, `status`, `extended_states`, `Dir::Cache`, `archives`, `pkgcache`, `srcpkgcache`, `Dir::Etc`, `sourcelist`, `sourceparts`, `preferences`, `preferencesparts`. `RootDir` and `APT::Default-Release` are not printed by default; the rule treats an absent one as unset. `apt-config -o RootDir=/chroot dump` ends with exit 100 and no output on both releases, which the library refuses as any failed command.
2. **The foreign cache parent fixture passes on both releases without the fallback option**: `TestApt_PD_AC061_ForeignCacheParentIsNeverOpened` and its counter-test, ten cases each (missing, link to a root-owned directory, link to a foreign directory, dangling link, real foreign directory; `archives/partial` present and missing), through the strict refresh, `EarlyCheck` and a whole section. The fallback `-o Dir::Cache=/var/cache/apt` is not used.
3. **The three no-pins options switch off every pin on both releases** (`TestApt_PD_AC075_NoPinsOptionsSwitchOffEveryPin`: pin in `preferences`, in `preferences.d`, and `APT::Default-Release`). **Correction of an earlier claim of this report:** the pin rule *does* depend on this. If an apt version ignored the options, the plan without pins would equal F and a pinned member would count as current. The fixture is the proof; it must run, and pass, for every release the archive table accepts. It has been run for bookworm and trixie only; Ubuntu and Raspberry Pi OS are unproven.

### The three CI failures: causes

All three were faults of the fixtures. The library behaved correctly each time; no library code changed for them.

| Test | Cause | Evidence |
|---|---|---|
| `TestApt_PD_AC061_CacheDirModeAndSandbox` | **Fixture.** It ran `apt-get ... --download-only ... install` through the fixture's command check without `Confirmed`. Since `3d699dc` the check allows a download only for a confirmed target, so the library refused it as "outside the fixed plan". Earlier fixtures got `Confirmed` through the install helper; this one did not | The refusal text names the download argument list; the test passes with `Confirmed` set, unchanged otherwise (`9faa765`) |
| `TestApt_PD_AC075_PinnedMemberSelected` | **Fixture.** The control section stayed open and so kept the three OFD locks until the test ended; the next world installed its packages with `dpkg -i`, and dpkg found its frontend lock held ("locked by another process with pid -1"). It was not the shared directory of built packages (only the `.deb` files are shared, and each key includes the package control text) and not leftover state: the failure reproduces with only these three tests in a fresh container | Passes with `s.Close()` after the control (`1c4dc34`) |
| `TestApt_PD_AC061_MovedAptDirectoriesRefuse` | **Fixture.** `apt-config -o RootDir=/chroot dump` itself exits 100 ("Error reading the CPU table", empty output) on both releases, even with `/chroot` present. The helper treated any exit error as a fatal test error. The library refuses a failed `apt-config` (R16); the fixture now passes the exit code in and the assertion (must refuse with R16) is unchanged | `1c4dc34` |

The security reviewer named the same three causes independently. Earlier, before CI, four more fixture faults were found and fixed in the same way: the watch of the foreign-cache fixture counted its own set-up events, the counter-test's cache setting was undone by the later-sorting `docker-clean` file, two tests (`AC060`, `AC062`) ran an install without `Confirmed`, and the fuzz harness used a one-letter package name.

### Library changes of this round, separately

Only what a finding needed (commit `bc1aff4`):
- `aptindex.go`: `LeftOutSummary` carries an unexported `made`, set by `computeLeftOut`; `NoneAvailableProven` needs it (S8-13). `sourceLabel` cuts the site at the first `/` before it looks for a user part (S8-20).
- `section.go`: `Target.LeftOut` answers only for a security target (S8-13); `HostCommand.Locked()` and a check for three descriptors in the section (S8-14); `Host.PackageLockBusy`, and `EarlyCheck` reads the journal first and leaves R14 to the locked step while the lock is busy (S8-15); `configFingerprintAt` covers `apt.conf` and `apt.conf.d` and `ReadState` takes it first (S8-16); `InstallAttempt.Started` tells the truth and `Verify` refuses an install that did not succeed (S8-17); `within` gives each step one deadline, 15 s for the comparison, 90 s for the check, 75 s for the marks (S8-18); `SecurityLists.KeySentence`, `RefreshLists` and `PlanRefuseRefreshFailed` (S8-21).
- `section_linux.go`, `section_other.go`: `LinuxHost.PackageLockBusy`, the descriptor check in `Run`, the new fingerprint.

New exported names: `RefreshLists`, `PlanRefuseRefreshFailed`, `Host.PackageLockBusy`, `HostCommand.Locked`, `SecurityLists.KeySentence`. All are covered by the unwired scan; nothing existing refers to them.

### Runs

Every run below is on the code as it is in `bc1aff4`; commits after it change only documents.

- **Real apt, same commands as the CI step** (`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -tags aptfixture ./internal/maintenance`, `--network none`, `RIOT_APT_FIXTURE=1`, `-test.run '^TestApt_'`, root, `/.dockerenv`):
  - normal order: bookworm (apt 2.6.2) 31 PASS, 3 SKIP, 0 FAIL; trixie (apt 3.0.4) 34 PASS, 0 SKIP, 0 FAIL. The three bookworm skips are exactly the ones the CI step now allows: `ForeignSignedByIsNotSecurity`, `MissingSignedByLosesToProvenIndex`, `EmbeddedKeyElsewhere`.
  - `-test.shuffle=on` (seeds 1797440056716682215 on bookworm, 1797440056754476581 on trixie): bookworm 31 PASS, 3 SKIP, 0 FAIL; trixie 34 PASS, 0 FAIL. The tests do not depend on their order.
- **`cmd/riot-maintenance` fixtures (`TestApt_PD_AC067_*`, slices 1 and 2) were not run** in this round: no code they use changed.
- Windows: `go build ./...` ok; `go test -count=1 ./...`: 31 packages ok, 0 failed (`TestSafety_EU_AC045_NoForbiddenProcess` passes since the lock test starts its apt through `w.try`).
- Linux `golang:1.26`, `-race`, `--network none`, packages `internal/maintenance`, `cmd/riot-agent-apply`, `cmd/riot-maintenance`, `internal/agent/collectors`: root: all ok, 742 PASS, 5 SKIP, 0 FAIL; uid 1000: all ok, 718 PASS, 29 SKIP (root-only tests), 0 FAIL.
- Fuzz on Linux, 30 s each: all nine targets (`FuzzPackageToken_PD_AC042`, `FuzzSimulationLine_PD_AC050`, `FuzzSimulationOutput_PD_AC050`, `FuzzDpkgQuery_PD_AC050`, `FuzzExtendedStates_PD_AC050`, `FuzzIndexTargets_PD_AC033`, `FuzzIndexReader_PD_AC033`, `FuzzOSRelease_PD_AC033` and `FuzzCompareDebVersion`) passed in the last complete pass. **One earlier pass reported `FuzzExtendedStates_PD_AC050` as FAIL, and that run kept no detail** (the output was cut by a `tail`). It did not recur in five further runs of that target (four of 30 s and one of 60 s) nor in the last complete pass, and no failing input was written; the cause is unknown. A harness fault or a resource limit of the container is possible, a real finding in `parseExtendedStates` cannot be excluded.
- `go vet` for linux amd64, arm64, arm, 386 over `internal/maintenance`, `cmd/riot-maintenance`, `cmd/riot-agent-apply`, `internal/agent/collectors`, and with `-tags aptfixture` over the first two: the same commands on `bc1aff4` are clean (Windows `go vet` over `internal/maintenance` and `collectors` too).
- Containers: `riot_s8b_*`, all `--rm`; none is running now. No volume was created.

### CI note

The step-level fixtures need the private library API and live in `internal/maintenance` (tag `aptfixture`). The CI step "Real apt plan library fixtures" builds that package and runs it on both images; since this round it runs both even when the first fails and fails on an unexpected skip.

### Assertions that changed, and why

- Known-defect tests turned into refusals: S8-02 (`..._ContradictionsProveNothing`), S8-03 (`..._PinnedMemberIsNotCurrent`), S8-04 (`..._PartialListIsNotComplete`, `..._FailedCommandDoesNotFinishTheList`), QA8-D2 (`..._ZFSWaitsWhileKernelFamilyIsLeftOut`), QA8-D1 (ungated).
- Reader limits: "last stanza without line end still counts" now refuses and the offers are incomplete (S8-04).
- Selection tests use the full plan without the removal (`resolvedFWithoutRemoval`); the plan with the removal gives R12 from the selection's pre-check.
- Family tests use instance keys and a pin oracle (`noPinsEvidence`).
- `parseIndexTargets` "key with a space": ` Odd Key: x` (now a continuation line) became `Odd Key: x`.
- os-release: an absolute link, an oversize file and an unsafe primary now refuse instead of reading `/usr/lib/os-release` (`TestReader_PD_C22_QA_SafeReadsRefuseWritableAndOversizeFiles` asserts the refusal where it asserted the fallback).
- planArgv tests set `Confirmed` and `Installed`; fixture runners set them for install and download runs.
- Simulation texts go through `consistentPlan`; QA and state tests use `RefusalCode(err)`.
- Fuzz harness names `pa`, `pb` instead of `a`, `b`.
- **This round:** `qa_plan_limits_test.go` asserted that an empty `LeftOutSummary{}` proves "none available" (`!(LeftOutSummary{}).NoneAvailableProven()` in the failure condition). That assertion described the defect S8-13; it now asserts that the empty value does *not* prove it. The scripted host of `section_test.go` now writes a reply to the command's sink, as the real host does, so list reads can be scripted.

### Deviations from the design and doubts

- `Host` and `HostCommand` are sealed (unexported fields); `LinuxHost` is the only host outside tests (S8-14 adds a scan of the whole module).
- Per-command limits are private constants in `section.go`; `planbudget.go` belongs to slices 6 and 9.
- `EarlyCheck` now probes the dpkg frontend lock through the host (`PackageLockBusy`): an addition to the `Host` interface that the ADD does not list, for S8-15.
- Pin presence means any entry in `/etc/apt/preferences.d` or the `preferences` file. A no-pins plan under a Binary-scoped Default-Release gives "not known".
- The duplicate lock descriptors of S8-14 are counted, not identified: three files of any kind pass the check in the section; `LinuxHost` passes them to the child unchanged.
- Only linux/amd64 fixtures were run. 386 and arm were vetted only. Real Ubuntu, Proxmox, Raspberry Pi OS, ZFS and GPU hosts were not tested.
- **Still unproven:** a green GitHub Actions run on this branch (the step changed and was not run there); the QA mutants against the new tests; the `cmd/riot-maintenance` fixtures of slices 1 and 2 in this round; Ubuntu and Raspberry Pi OS; pins by origin and with a negative priority; a real concurrent unattended upgrade for S8-15.
