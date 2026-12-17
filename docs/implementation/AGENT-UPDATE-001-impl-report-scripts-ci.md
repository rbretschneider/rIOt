# Implementation Report: AGENT-UPDATE-001, Developer C (scripts, CI, documents)

Engineer: Developer C. Date: 2026-12-16. Branch: `claude/inspiring-kepler-3dd941`.

## Built

| File | Notes |
|---|---|
| `scripts/install-macos.sh` | bash 3.2, `#!/bin/bash -p`, fixed `PATH`, one function called last. Fresh install, move, upgrade, interrupted-run recovery, restore on failure |
| `scripts/install-windows.ps1` | PowerShell 5.1, pure ASCII, `PSModulePath` reset, known-folder paths, absolute system programs, same cases |
| `scripts/stamp-installers.sh` | Stamps version and launcher hashes; every placeholder exactly once |
| `scripts/assert-release-build.sh` (extra) | Release gate of SEC-009 |
| `scripts/install_self_update_test.go`, `self_update_docs_test.go`, `release_assert_test.go` | Static script tests, stamp tool, docs, gate against a test-key build |
| `scripts/maintenance_packaging_test.go` | Asset list grows by the five new assets; checks unchanged |
| `test/e2e/guard`, `stubserver`, `badagent`, `badlauncher` | Guard (AC-043), stub server, fixtures |
| `test/e2e/selfupdate/*` (tag `e2e_selfupdate`, darwin or windows) | One ordered `TestSelfUpdate` with six phases on one installation |
| `.github/workflows/e2e-selfupdate.yml`, `ci.yml`, `release.yml` | See below |
| `README.md`, `CHANGELOG.md`, `.gitattributes` | FR-039; LF for the signed scripts |

Workflows: `ci.yml` gets `test-cross-platform` (macOS and Windows, explicit package list), `e2e-changes` (git diff against the base), `e2e` (reusable call) and the always-present summary `e2e-selfupdate`. `release.yml` builds three launchers, stamps, writes `checksums.txt` with the new assets last in the ADD's order, runs the gate, then signs and publishes. The `e2e` job always runs and `agent-binaries` (the release job) needs it. Default token permission is now `contents: read`; only `docker` (`packages: write`) and `agent-binaries` (`contents: write`) raise it.

## Deviations from the ADD

1. `scripts/assert-release-build.sh` and `scripts/testdata/assertprog` are not in Section 4. The SEC-009 assertions live in a script so the "fails on a build with a test key" test can run it.
2. `.gitattributes` is new: the signed scripts must keep LF on a Windows checkout.
3. `release.yml` top-level permissions changed from write to read (SEC-009.3); the two publishing jobs ask for their own.
4. The agent test step of `test-cross-platform` runs the whole package on Windows. On macOS it runs the tests of this story and the collectors, and they must pass: the older compose and Docker tests are made for Linux and one of them hangs there.
5. Missing rights (AC-035) is proved on macOS only: a Windows runner is always elevated. The exit-0 case of AC-009 is proved on macOS only: Windows has no graceful stop signal for the agent.
6. The guard prints `SKIP` and exits 0 when it refuses, so a developer run is harmless. The workflow fails when the log contains `SKIP` or lacks `--- PASS: TestSelfUpdate`.
7. The full `check` runs after the launcher is installed; before that the scripts run `check --before-install` after the folders are created (config is written in between).
8. Scripts print no "same launcher" decision from `version`; idempotence is decided by file hashes, the entry and the running launcher.

## Security conditions

| Condition | Met in | Tested by |
|---|---|---|
| SEC-001 (3, 4) | Both scripts: `check --before-install` right after `verify`, before `agent.yaml` or `install-backup` is read; exit 4 with inspect hint, never repair; macOS `mkdir -m` and `chown`; Windows `DirectoryInfo.Create(DirectorySecurity)` with SIDs, then owner/rules asserted | `install_self_update_test.go` (order, no repair), e2e AC-033 (CI) |
| SEC-002 | `#!/bin/bash -p`, fixed `PATH`, `curl -q --proto =https --proto-redir =https`; Windows `PSModulePath`, known folders, absolute `schtasks`; one function called last; README commands | `TestInstallSelfUpdate_SEC002_*`, `TestSelfUpdateDocs_SEC002_ExactCommands` |
| SEC-003 | `/private/var/root/riot-install.<random>`, `Program Files\riot-install-<random>`; assets copied first; removed at exit, leftovers swept | `TestInstallSelfUpdate_SEC003_*` |
| SEC-004 (script) | Move passes `--installed` only for the old agent; warnings from `stage` stderr are shown; old entry and file stay until success | e2e AC-031/032 (CI); refusal itself is A's |
| SEC-008 | `--key-file`, `--bootstrap-key-file`; values with control characters, quotes, backslashes refused; keys written by shell builtins and .NET only; README shows files only | `TestInstallSelfUpdate_SEC008_*`, e2e output search for the key |
| SEC-009 | Gate before signing; stamps compared with final files; read-only called workflow, no secrets, `persist-credentials: false`, hosted runners, test key made in the job, `cache: false` | `TestReleaseGate_SEC009*` (test-key build fails) |
| SEC-012 (script) | `wait` exit 13: nothing restored, exit 1 | `TestInstallSelfUpdate_SEC012_*` |

## What only CI can prove

Everything in `test/e2e/selfupdate`: the scripts and the launcher under real launchd and Task Scheduler, the macOS signature and quarantine check (AC-042), process lifetime after a kill, rollback timing with real clocks, the Windows DACL creation call, `schtasks` XML acceptance, and PowerShell 5.1 behaviour beyond the parser check. None of it ran on a developer machine. The run time per system is unmeasured; the estimate is 20 to 30 minutes, the job limit is 45.

## Assumptions about the launcher and agent (A must satisfy)

- `version` and `version --agent F` print the bare `x.y.z` on stdout.
- `stage` works with no `--installed` and no current agent (fresh install), needs the launcher lock (the scripts stop the entry first), prints `staged <32 hex>` or `same` last, and exits 4, 5, 6 as in the contract.
- `run` accepts state `ready` with no current agent file.
- `wait --healthy --launcher-version V` and `wait --id ID` exit 0, 10, 11, 12, 13 as specified.
- Uninstall removes the start entry first, and `install-backup` and the old agent file (SEC-012).
- `launcher.json` holds `state`, `last.state`, `last.at`, `failed.version`; logs are `agent.log` and `launcher.log` in the log folder.
- The failed event of a refusal names the hash (`checksum mismatch ... <hex>`), the signature, and the unsafe folder path; the failed event after a rollback names both versions.
- An agent started without a launcher registers `self_update {supported:false, reason:"no_launcher"}`; the setting `agent.update_confirm_minutes` is kept when the agent rewrites `agent.yaml`.

## Test run

`go test ./scripts/ -run 'InstallSelfUpdate|SelfUpdateDocs|ReleaseGate|MaintenanceReleaseChecksums'`, `go test ./test/...`, `go vet -tags e2e_selfupdate ./test/...` for GOOS darwin, windows and linux: green on the last run. The full `go build ./...` was red because of a half-finished edit in `internal/agent` by Developer A.

## Round 3: QA defects D-01, D-02, D-03, D-06, D-07 and missing behaviour tests

| Point | Change |
|---|---|
| Windows owner | `New-ProtectedSecurity` sets the owner to Administrators in the create call. `Set-AdminOwner` (owner only) runs after every file the script creates in the layout: tmp launcher, new and previous launcher, `agent.yaml`, `task.xml` and `case` in the backup. All before the launcher's full check. |
| D-01 | Exit-4 text (`Write-FolderHelp`) prints, for the root named (`%ProgramData%\riot` or `C:\Program Files\riot`), a look-first step and the three `icacls` commands. There is no repair switch (SEC-001.3 kept). macOS prints `chown root:wheel`, `chmod -N`, `chmod go-w` for the named own folder. README step added. |
| D-02 | e2e: `go test -timeout 70m`, job `timeout-minutes: 85`; comment corrected. |
| D-03 | No safe way without `/DISABLE` was found (the one-minute trigger would start the old launcher again while it is replaced). The window is kept and announced before it (`Write-DoNotClose`), and in the README. A re-run finishes or restores. |
| D-06 | `\z` in `Assert-SafeValue`, server URL, stamps, staged id; `-cmatch` for the hex patterns (PowerShell `-match` is case-insensitive). macOS: `whole_match` rejects values with a line feed before `grep` (grep tests each line alone). |
| D-07 | One overall limit of 900 s. Downloads together 150 s, idle wait 120 s, healthy wait 120 s, trial wait 420 s (above the 5 minute confirmation plus rollback). Before the first change, the script refuses (exit 1, nothing changed) when the time left is under the waits after the change plus 60 s. |
| Interrupted run | `recover_interrupted` / `Resume-Interrupted` wait for the launcher state to be idle before they delete the old agent and the backup. |
| e2e | AC-032 cases assert exactly exit 1 and that the failure came after the start entry was written (output markers). The failed-upgrade cases assert the output too. New `safety_test.go`: D-01 (Windows: exit 4, nothing changed, printed commands run as printed, then the older-release probe passes), fake tools first in PATH or PSModulePath never run, TMPDIR/TEMP of another folder unused, data folder owned by an ordinary user plus a planted install-backup refused with exit 4 and nothing changed. |

Unproven (needs the CI runners): that `SetOwner(Administrators)` is accepted in the create call on the runner; that the three printed commands really leave the root and every direct entry passing the strict rule (owner Administrators, protected DACL, SYSTEM and Administrators only); that `icacls /setowner` works on entries owned by another user; that setting the owner to Users in the foreign-owner test is allowed (falls back to a Users grant); the fake PSModulePath test (the script resets the path, so the marker must stay absent); timing of the 70 minute limit.
