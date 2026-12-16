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
