# Implementation Report, AGENT-UPDATE-001, Developer A (launcher and agent)

Story ID: AGENT-UPDATE-001. Engineer: Senior Dev Agent. Date: 2026-12-16.
This is the "Developer A" section; B and C wrote their own files in the same folder.

## What was built

| Package or file | Content |
|---|---|
| `internal/launchproto` | Contract of ADD 6: layout (known-folder API on Windows), env names, JSON types, tokens, bounded strict reader, atomic writer |
| `internal/trustpath` | Folder checks. `aclparse.go` (macOS `ls -lde` text, always reads lines after the first) and `winrights.go` (DACL rule on plain values) have no build tag and are tested everywhere; POSIX owner/mode/link walk; Windows owner/DACL via x/sys |
| `internal/startentry` | Names, `Remove`, `Exists`, `Bootout` |
| `internal/launcher` | Engine (state machine, tick driven, fake clock in tests), preflight, swap, rollback by rename, commit, trial, uninstall, `stage`, `wait`, `verify`, `version`, `check`, rotating logs, lock, process start, job object |
| `cmd/riot-launcher` | Entry point |
| `internal/agent/launcher_mode.go`, `managed_update.go` | Env, capability, confirmation, stdin stop, managed pipeline, refusal memory, watcher, uninstall |
| Edited agent files | `agent.go`, `register.go`, `heartbeat.go`, `commands.go`, `updater.go`, `signed_update_handoff.go`, `config.go`: small early branches, all behind `a.su.launcher != nil` |
| `go.mod`, `Makefile` | `x/sys` direct; launcher builds in `build-agent-all` |

`a.su.launcher` is set only by `Run` on a non-Linux system, so Linux and every existing test take the old paths.

## Deviations from the ADD

1. File names: `proc_unix.go`/`lock_unix.go` (build tag `!windows`) instead of `_darwin`/`_other`; `trust.go`, `engine.go`, `proc.go` added. Same content.
2. Rollback is a rename of `previous` (hash checked against `sha_old`) as SEC-005 requires; the ADD step 16 copy is not used. After a rollback no `previous` file exists until the next swap.
3. A staged file that equals the current agent is accepted as a no-op by the launcher (`last.state = installed`), so `stage`/`run` agree with `same`.
4. `agent.update_confirm_minutes` has its own spec (`updateConfirmSpec`) beside `agentLimitSpecs`, because the existing GROWTH tests iterate that map and must stay unmodified. `Validate` warns once for a corrected value.
5. No code signing step on macOS: the launcher writes the verified bytes from memory, so no quarantine flag appears and the hash is untouched. AC-042 is a CI check (C).
6. "Disk full" for the agent download is covered by the error classifier test only; the launcher paths (incoming write, copy of previous, every state write) have injected ENOSPC tests.
7. The report file is `AGENT-UPDATE-001-impl-report-launcher-agent.md`, matching the names B and C used.

## Contract notes for C (all hold)

- `version` and `version --agent PATH` print one bare `x.y.z` line.
- `check [--before-install]`: exit 0 prints `safe`; exit 4 prints `unsafe: <path>: <reason>` on stdout.
- `stage --dir D --agent-asset A [--installed P]`: needs the launcher lock (exit 5 when held; the launcher folder must exist); last stdout line `staged <32 hex>` or `same`; a `--installed` file that is unsafe, linked or too big is not copied: one `warning: ...` line on stderr, exit 0, no current agent. Works without `--installed` and without a current agent. Verification failure: exit 3. A running update: exit 11.
- `wait --id ID --timeout S` exits 0 installed, 10 rolled back (trial token), 11 refused, 12 timeout, 13 uninstalled. `wait --healthy --launcher-version V --timeout S`: 0 or 12 (13 when uninstalled).
- `verify` exits 3 on any mismatch (signature, list, agent, launcher, script).
- `run`: exit 5 when another launcher holds the lock. State `ready` with no current agent works (fresh install: `starts=0`, no previous, a failed trial ends as `error` with the words "(no previous version could be restored)" and the bad file keeps being retried with the pause).
- `launcher.json` has `state`, `last.state`, `last.at`, `failed.version`, `running.{launcher_version,confirmed}`. Logs: `agent.log`, `launcher.log` (+ `.1`) in the log folder.
- Uninstall removes the start entry first, then `install-backup` and the old agent file, config, data, logs; `uninstall.json` last; macOS `launchctl bootout` as the last act.
- Unsafe-folder refusals put the path in the status message, so the agent's "failed" event names it. Hash refusals name both hashes; the rollback event names the failed and the running version.
- Agent without a launcher registers `self_update {supported:false, reason:no_launcher}`; Linux omits the field.
- `agent.update_confirm_minutes` survives the agent rewriting `agent.yaml` (value written back as read).

## Conditions

| Condition | Where met | Test |
|---|---|---|
| SEC-001 (1, 2) | `launcher/trust.go`, `trustpath.Check`, `check --before-install` | `trustpath_test` SEC001, `cli_test` SEC001 |
| SEC-002 | `launchproto/paths_windows.go` (known folders), `BuildEnv` passes `PROGRAMDATA`, `startentry` absolute paths | `misc_test` AD008 env |
| SEC-004 | `stage.go copyInstalled`, `launchproto.OpenRegular` | `cli_test` SEC004 |
| SEC-005 | `swap.go performRollback`, `startTrial` | `update_test` SEC005 (four tests) |
| SEC-006 | `logs.go`, trust of the log folder, `capabilityRefresh` | `misc_test` LogsSEC006 |
| SEC-007 | `trustpath/aclparse.go`, `acl_darwin.go` | `trustpath_test` SEC007 |
| SEC-010 | `embedded.go` | `misc_test` EmbeddedSEC010 |
| SEC-011 | unexported `skipVersionCheck`/`fault`; `ProductionConfig` | `misc_test` ConfigSEC011 |
| SEC-012 | `uninstall.go`, `wait` exit 13 | `misc_test` UninstallSEC012 |

AC map: 001-004, 006-009, 011-016, 018, 019, 022 in `launcher/update_test.go`; 017 in `crash_test.go` (a fault after every hit, good and bad version, then a new engine; about 40 cases); 005 in `trustpath` and `update_test`; 038, 040 in `misc_test.go`; agent side 001, 002, 004, 005, 008, 020, 021, 023, 024, 025, 026, 037, 041 in `internal/agent/managed_update_test.go` and `launcher_mode_test.go`. AC-010, 030-036, 042 are CI end-to-end (C).

## Test results

- `go test ./internal/launcher/`: ok (about 95 s on Windows, most of it the 40 crash cases with fsync).
- `go test ./internal/agent/... ./internal/launchproto ./internal/trustpath ./internal/startentry ./internal/models ./internal/maintenance`: ok on Windows, existing agent tests unmodified.
- `go build ./...` and `go vet` of my packages with `CGO_ENABLED=0` for darwin/amd64, darwin/arm64, linux/amd64, linux/arm64, windows/amd64: clean. Test binaries of `internal/agent` and `internal/launcher` compile for darwin and linux.
- Not run: the macOS-only tests (`acl_darwin_test.go`, real `ls -lde`), and all Linux/macOS test runs (no Docker used; these run on the CI runners).

## Code review changes

Found by reading the launcher and agent code after both parts were together:

1. `launchproto`: opening and replacing a state file is retried for about one second when another program holds it (Windows only). A virus scanner or a `wait` that read `launcher.json` could have turned a good update into a rollback.
2. `loadState`: a held `launcher.json` is retried before it is treated as damaged.
3. `RotatingLog`: a rotation that kept failing led to endless recursion. The log is now emptied when it cannot be rotated.
4. `finishRollback`: the previous agent starts also while the disk is full; storing the result is repeated.
5. `tickTrial`: a gap of more than 45 s between two looks is a sleeping machine and does not count (the clock goes on during sleep on Windows).
6. `stage`: the confirmation of the former run is cleared, so `wait --healthy` cannot pass on it.
7. Windows access lists: the SID is read only from the two entry types that have it at that place.
8. Agent: a hand-off is removed when the launcher refuses. It blocked later automatic checks and was reported again after a restart.
9. End-to-end test of AC-005: the folder is opened after the agent started; an agent that starts with an unsafe folder asks for no update at all.

## Notes for QA

- The launcher tests build tiny fixture programs with `go build`; `go` must be on the path.
- Tests never start the real agent or launcher, never touch `Program Files` or `ProgramData`, and use temp folders and a fake process starter. `performUnmanagedUninstall` refuses to run for real inside a test binary.
- Residual: on Windows the launcher cannot delete its own running `.exe` (D-09).
