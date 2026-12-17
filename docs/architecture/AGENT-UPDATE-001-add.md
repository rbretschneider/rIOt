# Architecture Decision Document

| Field | Value |
|---|---|
| Story ID | AGENT-UPDATE-001 |
| FRD reference | docs/requirements/AGENT-UPDATE-001-frd.md |
| Author | Architect Agent |
| Date | 2026-12-16 |
| Status | DRAFT, for review in the PR |
| Base | main at 9e4a224 (v2.90.0) |

## 1. Summary

A small root/SYSTEM program, `riot-launcher`, becomes the process that launchd or Task Scheduler starts. It starts the agent, restarts it, verifies and swaps staged releases, and rolls back. The agent downloads and stages; the launcher repeats every check on the bytes it installs, as `riot-agent-apply` does on Linux, and answers in the same `maintenance.UpdateStatus` shape. The server stores one capability per device and stops offering updates that cannot work.

**Answers to the FRD questions**

- **Q-1: no.** Only `SendCommand` (`handlers/commands.go`) and `BulkUpdateAgents` (`handlers/fleet.go`) create `agent_update`, both on a person's request. `handlers/auto_update.go` dispatches only `docker_update` and `os_update`. The command payload has no origin, so the agent could not tell the difference, but it does not need to.
- **Q-2: not soundly.** Deriving it from system and version cannot see a missing launcher or an unsafe folder, and memory is lost on restart. Migration with two columns (AD-012).
- **Q-3: yes, 2 to 7 minutes fits.** 9 minutes is the agent's own execution context, which ends at the hand-off. The server deadline for `agent_update` is 15 minutes. Worst case: 5 preparation + 2 hand-over + 7 trial + 1 = 15, normally below 14. The 10-minute self-update bound starts at `started`, which managed agents send after acceptance, so download time is outside it.

## 2. Technical Context

- `internal/agent/updater.go`: `updatePipeline` downloads, verifies, stages, then `applyStaged` uses `sudo systemd-run`. Off Linux that always fails.
- `signed_update_handoff.go`: the hand-off file and `matchingSignedStatus` (same hash, `updated_at` not before `requested_at`) already survive a restart and report once. The watcher calls `systemctl` and has no time limit.
- `internal/releasekey`: key compiled in, replaceable only by `-ldflags -X`. Reused unchanged.
- `internal/maintenance`: `UpdateStatus` is usable on every system. Imported, never modified (other story).
- Release builds do not use `-trimpath`, so Go records `-ldflags` in the binary. The version can be read without running it.
- Today: macOS label `com.riot.agent`, plist in `/Library/LaunchDaemons`, agent `/usr/local/bin/riot-agent`. Windows task `rIOt agent`, agent `C:\Program Files\riot\riot-agent.exe`, data `C:\ProgramData\riot`.
- `internal/agent` tests pin `sudo` literals, process runners and power verbs per file. New code must pass them unmodified.

## 3. Architecture Decisions

### AD-001: A launcher as the parent of the agent
**Decision.** `riot-launcher run` is the only start entry. It owns the agent process, the swap and the rollback. It has no network code and reads only files in its own folders.
**Rationale.** The part that judges the new version must not be the new version, and must outlive it.
**Alternatives.** One-time watchdog job: a second scheduled thing that can be lost or run twice, and it does not restart the agent. Launcher as child of the agent: dies with it. Windows service: needs a service implementation and gives macOS nothing. Self-replacing agent: a crashing version cannot restore its predecessor. Swap whenever the agent exits: every refusal would cost a restart.
**Consequences.** One manual step per machine. The launcher changes only through the script.

### AD-002: Packages
**Decision.**

| Package | Content | Imported by |
|---|---|---|
| `internal/launchproto` | Paths, env names, JSON types, tokens, bounded strict read, atomic write | agent, launcher |
| `internal/trustpath` | Folder checks (darwin, windows, stub) | launcher |
| `internal/startentry` | Label, plist path, task name, `Remove`, `Exists` | launcher, agent (unmanaged uninstall) |
| `internal/launcher` | CLI, loop, state, checks, swap, trial, logs, process and lock code | `cmd/riot-launcher` |

`verify` and `version` work on every system; `run`, `stage`, `wait`, `check` return exit code 1 "unsupported" outside macOS and Windows.
**Rationale.** OS permission code stays out of `internal/agent`, whose safety tests restrict it. **Consequences.** `golang.org/x/sys` becomes a direct dependency at the same version.

### AD-003: Layout
**Decision.**

| Item | macOS | Windows |
|---|---|---|
| Program folder | `/opt/riot/bin` | `C:\Program Files\riot\bin` |
| Launcher, agent | `riot-launcher`, `riot-agent` | same with `.exe` |
| Previous, incoming | `riot-agent.previous`, `riot-agent.new` | `riot-agent.previous.exe`, `riot-agent.new.exe` |
| Launcher folder | `/var/lib/riot/launcher` | `%ProgramData%\riot\launcher` |
| Logs | `/var/log/riot/agent.log`, `launcher.log`, each + `.1` | `%ProgramData%\riot\logs\`, same names |
| Config, identity | unchanged, `/etc/riot` | unchanged, `%ProgramData%\riot` |

The launcher folder holds `launcher.json`, `pending.json`, `status.json`, `confirm.json`, `uninstall.json`, `uninstall-result.json`, `launcher.lock` and `staged/` (`riot-agent[.exe]`, `checksums.txt`, `checksums.txt.sig`).
Folders are 0700 root:wheel, except `/opt/riot`, `/opt/riot/bin` and `/var/log/riot` (0755). On Windows they have a protected DACL: SYSTEM and Administrators full control only.
**Rationale.** New paths leave the old agent untouched until the move succeeds. **Alternatives.** `/usr/local`: user-writable on Intel Macs with Homebrew. `/Library/Application Support`: space in the path and permissions changed by other products.
**Consequences.** `/opt` is missing on a stock Mac; the script creates it root:wheel 0755.

### AD-004: Two checks, and the version is read without running the file
**Decision.** The agent verifies after the download as today. The launcher then, before any swap and while the old agent still runs: checks folders (AD-009); reads the three staged files once into memory within the limits; verifies signature, exact asset entry and SHA-256; reads the embedded version with `debug/buildinfo` (`-X main.version=` in the `-ldflags` setting); requires it to equal `target_version` and to be newer than the running version; writes the verified bytes to the incoming file with exclusive create and fsync. For origin `install` the same version is allowed and older is refused.
**Rationale.** The embedded version is covered by the signed hash, so an old genuine release offered as new is refused before it starts. This closes the AGENT-HARDEN-001 AD-010 gap on these systems.
**Alternatives.** Run the file with `--version`: executes it before the trial and current agents would start a second daemon. **Consequences.** Adding `-trimpath` would stop all updates, so release and CI assert that the version is readable for every macOS and Windows agent.

### AD-005: Launcher state machine
**Decision.** States `idle`, `ready`, `trial`, `rollback` in `launcher.json`. All writes are temp file, fsync, rename, fsync folder (macOS). One goroutine owns the state: 1 second tick, child exit, stop signal.

| Step | Order of writes |
|---|---|
| Accept | 1. incoming file. 2. state `ready`. 3. status `accepted`. 4. remove `pending.json` and `staged/` |
| Hand-over | 5. wait up to 120 s for the agent to exit, then stop it |
| Swap | 6. hash incoming again. 7. copy current to previous (temp, fsync, rename) and check its hash. 8. state `trial`, starts 0. 9. rename incoming over current |
| Each start | 10. starts + 1 is stored, then the process is started |
| Commit | 11. state `idle`, `last` = installed, `failed` cleared. 12. status `installed`. 13. clean up |
| Rollback | 14. state `rollback` with reason. 15. stop the agent. 16. copy previous to incoming, rename over current. 17. state `idle`, `failed` and `last` stored. 18. status `error`. 19. clean up, start |

On start the launcher hashes the current file and continues:

| State | Current file is | Action |
|---|---|---|
| `ready` | old | from step 6. If the incoming hash is wrong: refuse, `idle` |
| `trial` | old | incoming valid: redo 9; otherwise roll back (nothing to copy) |
| `trial` | new | if starts < 3 go on with step 10, else roll back |
| `trial`, `rollback` | neither or missing | from step 14 |
| `rollback` | old | from step 17 |
| any | - | if `status.json` differs from `last`, write it again with the time in `last` |

Windows renames are retried 10 times, 500 ms apart (antivirus). If step 9 still fails, the old file is still current and the update ends as `swap_failed`. Rename gives a new inode on macOS, which avoids the code-signing cache of the old file. Cleanup runs at every `idle`, so nothing accumulates.
If `launcher.json` is unreadable it is renamed to `launcher.json.bad` (one copy), state is `idle`, and the current agent runs; if current is missing, previous is restored.
**Consequences.** Current is only ever replaced by rename, so it is never missing or partial.

### AD-006: Trial, confirmation and pauses
**Decision.**
- The agent writes `confirm.json` after the first accepted registration or heartbeat of every managed process.
- Commit needs: matching launch ID and PID, `agent_version` equal to the target, the current file hashed as `sha_new` before that start, and the same process alive 60 s later, all within the confirmation time.
- Roll back when the confirmation time is used up, or when a third start has ended. A wrong version rolls back at once.
- Time used is measured with the monotonic clock from the first start, including pauses, and stored every 10 s. Machine-off time is not counted.
- Pause between starts: 1, 2, 4 ... 60 s, reset after 60 s of running. It applies to any exit code, in and outside a trial. A restored version that fails is retried forever with the pause.
- `confirm_seconds` comes from `pending.json` and is clamped again to 120..420 (300 for `install`).

**Alternatives.** Launcher asks the server itself: adds network and credentials to the trusted part.

### AD-007: Channel between launcher and agent
**Decision.** Environment variables carry facts to the agent, files carry answers (Section 6). The launcher removes inherited `RIOT_LAUNCHER_*` values. The agent reads them once at start and unsets them, so its children do not inherit them. The files are in a folder only root/SYSTEM can write; the launch ID only separates one start from another and is not a secret. All files are read without following links, at most 64 KiB, unknown fields refused.
**Rationale.** A process that could forge these files is already root. **Alternatives.** Socket or named pipe: more code for the same trust.

### AD-008: Process lifetime
**Decision.**
- **One instance:** `launcher.lock` with `flock` (macOS) or an open without sharing (Windows). A second launcher exits with code 5 and touches nothing.
- **Stop:** the launcher holds the agent's stdin pipe. End of file means "stop gracefully". macOS also sends SIGTERM. After 20 s the process is killed. On SIGTERM or shutdown the launcher does this and exits; a stop is not a failed start.
- **Launcher dies:** stdin closes, so the agent ends. In addition, macOS keeps the child in the launcher's process group, which launchd kills (`AbandonProcessGroup` is not set), and on Windows the launcher puts itself in a kill-on-close Job Object before it starts anything.
- **Start entry:** macOS `RunAtLoad`, `KeepAlive`, `ThrottleInterval` 10. Windows uses two triggers, at startup and every minute without end, with `MultipleInstances=IgnoreNew`, no time limit and no battery conditions.

**Rationale.** Task Scheduler's "restart on failure" does not reliably react to a killed process; the minute trigger does not depend on the exit code. **Consequences.** After a launcher kill on Windows the agent is back within about one minute.

### AD-009: Folder checks
**Decision.** Checked: program folder, launcher folder, the launcher, current and previous files, and every ancestor. Any error means unsafe. The result is the first offending path. It runs at launcher start (capability) and before every swap. A missing agent file is not unsafe: on a first install or a move it appears with the first swap, and its folder is checked in any case.

| Rule | macOS | Windows |
|---|---|---|
| Owner | root | SYSTEM, Administrators or TrustedInstaller |
| Permissions | no group or other write bit | no listed right for anyone else; a missing DACL is unsafe |
| Links | ancestors may be root-owned links (`/var`), followed up to 8; program and state items may not | any reparse point is unsafe |
| ACL | `/bin/ls -lde` with a fixed environment; any `allow` entry with a write-like right is unsafe | allow entries are read; deny entries ignored; unknown allow types unsafe |

Windows rights: on our own folders and files every write right is forbidden, also in inherit-only entries, except for `CREATOR OWNER`/`GROUP`. On ancestors inherit-only entries are skipped, and only rights to replace, remove or re-permission our path are forbidden: `DELETE`, `DELETE_CHILD`, `WRITE_DAC`, `WRITE_OWNER`, generic write/all. Creating other items, as Users may in `C:\` and `C:\ProgramData`, is allowed.
**Alternatives.** Reading macOS ACLs through cgo: cross-builds have no cgo.

### AD-010: Agent behaviour
**Decision.** All new behaviour is behind `runtime.GOOS != "linux"` plus a field `a.launcher` (nil when unmanaged). The Linux path has no changed statement order, file content or event.

| Case | Behaviour |
|---|---|
| Automatic, managed | Skip silently when the target is not newer than the failed version, or an unreported hand-off exists. Otherwise: `available`, prepare within one 5-minute budget, stage, hand-off file, `pending.json`, wait for status. `accepted`: send `started`, exit |
| Refusal | Agent keeps running. One `failed` event; `{version, token}` is stored in `update-refusal.json` in the data folder; the same pair again sends nothing, including `available` |
| Command, managed | Same steps. Refusal is the command's error result. After `accepted` the command stays pending through the existing in-flight marker. A failed version is allowed |
| After restart | The existing recovery reads `status.json`: `installed` sends completed; `error` sends failed with reason, failed version and running version |
| Unmanaged | Automatic: no events, one log line per process start. Command: error "This agent cannot update itself on this device. Update it by hand with the install script of the new release." |
| `dev` build, `auto_update: false` | As today |

The managed watcher does not call `systemctl` and gives up after 10 minutes with "the launcher gave no result; running version X". Hand-offs get a field `launcher` (omitted when false). Off Linux, an unreported hand-off without it comes from an old agent and is removed without an event.
New setting `agent.update_confirm_minutes` uses the existing `LimitInt` pattern: default 5, range 2..7, one warning when corrected.
**Consequences.** On managed devices `started` follows the download.

### AD-011: Uninstall
**Decision.** Managed: the agent writes `uninstall.json`; the launcher handles it before any trial logic. Order: remove the plist or `schtasks /Delete`; write the result; stop the agent; remove agent files, config, data and logs (what Linux removes, plus the new layout); remove the launcher where possible; remove `uninstall.json` last; macOS `launchctl bootout system/com.riot.agent`, Windows exit 0. The agent waits up to 30 s for the result and returns it as the command result. After an interruption the launcher finds the request and goes on.
Unmanaged off Linux: the agent removes the start entry through `internal/startentry`, then files, then macOS `bootout` as the last act.
**Rationale.** The launcher outlives the agent, and the entry is gone before anything stops. **Consequences.** A running `.exe` cannot be deleted, so `riot-launcher.exe` and its empty folder may stay (D-09).

### AD-012: Capability storage
**Decision.** Migration `000037_device_self_update` adds `self_update` and `self_update_reason` to `devices`. One Go function decides: `yes` = automatic; `no` = manual; empty = manual for `macos` and `windows`, otherwise automatic. The device JSON gets two computed fields, filled at the repository scan sites. No custom `MarshalJSON` on `Device`: it is embedded in `ListDevices` and would hide the outer fields.
**If another branch also uses 000037,** the branch merged second renumbers to the next free number. Never leave a gap: golang-migrate skips a lower number that arrives later.
**Alternatives.** Memory map: wrong after every server restart. JSON in an existing column: mixes unrelated data.

### AD-013: Scripts and trust
**Decision.** Two release assets, `install-macos.sh` and `install-windows.ps1` (PowerShell 5.1). The release workflow stamps the version and the launcher hashes into them. Order in each run: rights, parameters, stamp; private temp folder; get launcher, agent, `checksums.txt` and signature; compare the launcher with the stamped hash; only then run `riot-launcher verify`, which checks the signature and the hashes of launcher, agent and the script file itself. Nothing on the machine changes before this passes. An unstamped script, or one without a file path (piped), refuses.
**Rationale.** The operator's trust is the HTTPS download of the script (D-07); the stamp carries it to the launcher, which then enforces the release key.
**Alternatives.** Ed25519 in shell or PowerShell 5.1: not available on stock systems.

### AD-014: One-time move uses the same trial
**Decision.** `riot-launcher stage` copies the installed agent to the new current, stages the release with origin `install` and prints the request ID. The script saves the old plist or task XML, replaces the entry under the **same name**, starts it and runs `riot-launcher wait`. On failure it restores the old entry and starts it. The old binary is deleted only after success.
If the script dies, the launcher still finishes the trial or rolls back to the copied old agent, so a working agent runs. The next script run finds `install-backup/` and either finishes the cleanup or restores.
**Consequences.** Old and new entry can never both be active, because they share one name.

### AD-015: Test seams
**Decision.** Paths, limits and timings are compile-time constants passed as a struct from `cmd/riot-launcher` to `launcher.New`. Tests pass their own struct, clock, process starter and fault points through the Go API. The test key enters only by `-ldflags -X .../releasekey.PublicKeyBase64`. No environment variable or flag of the production binaries weakens a check or shortens a time.
End-to-end tests use the real 60 s settle time and the 2-minute minimum through the public setting. Bad agents and a launcher that fails to run are separate fixture programs under `test/e2e`.

## 4. Component Changes

**Step 0, first commit, before the parallel work:** all of `internal/launchproto` (A) and the registration field in `internal/models` (B). After that the file sets are disjoint.

**Developer A: launcher and agent**

| Action | File | Purpose |
|---|---|---|
| CREATE | `internal/launchproto/{proto,files}.go`, `paths_{darwin,windows,other}.go` | Contract of Section 6 |
| CREATE | `internal/trustpath/{trustpath,aclparse}.go`, `trustpath_{darwin,windows,other}.go` | AD-009; ACL text parser without build tag |
| CREATE | `internal/startentry/startentry.go`, `startentry_{darwin,windows,other}.go` | Names, removal |
| CREATE | `internal/launcher/{cli,loop,state,preflight,swap,trial,status,embedded,uninstall,stage,wait,logs}.go` | AD-004 to AD-006, AD-011, AD-014 |
| CREATE | `internal/launcher/proc_{darwin,windows,other}.go`, `lock_{darwin,windows,other}.go` | AD-008 |
| CREATE | `cmd/riot-launcher/main.go` | Constants, CLI entry |
| CREATE | `internal/agent/launcher_mode.go` | Env, stdin stop, confirmation, capability |
| CREATE | `internal/agent/managed_update.go` | Managed pipeline, watcher, refusal memory |
| CREATE | `*_test.go` next to each of the above | Section 8 |
| MODIFY | `internal/agent/updater.go`, `signed_update_handoff.go` | One early branch each; `launcher` field |
| MODIFY | `internal/agent/commands.go` | One early branch in `handleTriggerUpdate` and in `handleUninstall` |
| MODIFY | `internal/agent/agent.go`, `register.go`, `heartbeat.go` | Read env, stop on stdin end, send capability, confirm |
| MODIFY | `internal/agent/config.go` | New setting |
| MODIFY | `go.mod`, `Makefile` | Direct `x/sys`; launcher builds in `build-agent-all` |

**Developer B: server and dashboard**

| Action | File | Purpose |
|---|---|---|
| CREATE | `internal/models/self_update_capability.go` | Type, reason list, decision rule |
| CREATE | `cmd/riot-server/migrations/000037_device_self_update.{up,down}.sql` | Section 5 |
| MODIFY | `internal/models/device.go` | Registration field, computed fields |
| MODIFY | `internal/server/db/device_repo.go`, `interfaces.go` | Columns, scans, `manual` per version |
| MODIFY | `internal/server/handlers/{handlers,commands,fleet}.go` | Registration, refusal, bulk count |
| MODIFY | `internal/testutil/mocks.go` | New field |
| CREATE | `web/src/utils/manualUpdate.ts`, `web/src/components/ManualUpdate.tsx` | Reason texts; label and steps per system |
| MODIFY | `web/src/pages/{DeviceDetail,FleetOverview}.tsx`, `web/src/pages/settings/AgentManagement.tsx` | Replace button, counts, toasts |
| MODIFY | `web/src/api/{client,demo-client,demo-data}.ts`, `web/src/types/models.ts` | New fields |
| CREATE | Tests next to each of the above | Section 8 |

**Developer C: scripts, release, CI, documents**

| Action | File | Purpose |
|---|---|---|
| CREATE | `scripts/install-macos.sh`, `scripts/install-windows.ps1` | AD-013, AD-014 |
| CREATE | `scripts/stamp-installers.sh` | Stamps a `dist` folder; used by release and tests |
| CREATE | `scripts/install_self_update_test.go`, `scripts/self_update_docs_test.go` | Static script and document tests |
| MODIFY | `scripts/maintenance_packaging_test.go` | Add the five new assets to its list; checks stay |
| CREATE | `test/e2e/guard/guard.go` + test | NFR-010 guard |
| CREATE | `test/e2e/selfupdate/*_test.go` (tag `e2e_selfupdate`) | CI scenarios |
| CREATE | `test/e2e/stubserver/`, `test/e2e/badagent/main.go`, `test/e2e/badlauncher/main.go` | Fixtures |
| CREATE | `.github/workflows/e2e-selfupdate.yml` (`workflow_call`) | macOS and Windows jobs |
| MODIFY | `.github/workflows/{ci,release}.yml` | Call it; build, stamp, sign, assert, publish |
| MODIFY | `README.md`, `CHANGELOG.md` | FR-039; replace the "Linux only" limitation |

Nothing is deleted. Files of PATCH-DASH-001 and `scripts/install.sh` are not touched.

## 5. Data Model Changes

`devices`, migration 000037 (down drops both columns):

| Column | Type | Values |
|---|---|---|
| `self_update` | `TEXT NOT NULL DEFAULT ''` | `''` not reported, `yes`, `no`; CHECK on these three |
| `self_update_reason` | `TEXT NOT NULL DEFAULT ''` | `''`, `no_launcher`, `launcher_too_old`, `unsafe_folder`, `unknown` |

Every registration overwrites both, so an agent that stops reporting goes back to `''`.

## 6. API / Interface Contract

### 6.1 Environment, launcher to agent

| Variable | Value |
|---|---|
| `RIOT_LAUNCHER_PROTOCOL` | `1`; below the agent's minimum means `launcher_too_old` |
| `RIOT_LAUNCHER_VERSION` | launcher version |
| `RIOT_LAUNCHER_LAUNCH_ID` | 32 hex characters, new for each start |
| `RIOT_LAUNCHER_SELF_UPDATE` | `yes` or `no` |
| `RIOT_LAUNCHER_REASON`, `RIOT_LAUNCHER_DETAIL` | token and local path when `no`; the path is logged, not sent |
| `RIOT_LAUNCHER_FAILED_VERSION` | failed version or absent |

The agent is started as `riot-agent -config <fixed config path>`. No protocol variable means unmanaged (`no_launcher`).

### 6.2 Files (JSON, `version: 1`, times RFC 3339 UTC, hashes lower-case hex)

| File | Writer | Fields |
|---|---|---|
| `pending.json` | agent or `stage` | `id` (32 hex), `origin` (`auto`, `command`, `install`), `target_version`, `from_version`, `sha256`, `confirm_seconds`, `requested_at` |
| `status.json` | launcher | exactly `maintenance.UpdateStatus`; states used: `accepted`, `installed`, `error`; `updated_at` = later of now and `requested_at` |
| `confirm.json` | agent | `launch_id`, `pid`, `agent_version`, `confirmed_at` |
| `uninstall.json` | agent | `id`, `requested_at` |
| `uninstall-result.json` | launcher | `id`, `state` (`unregistered`, `error`), `message` |
| `launcher.json` | launcher | below |

```json
{
  "version": 1,
  "state": "idle | ready | trial | rollback",
  "update": { "id": "", "origin": "", "target_version": "", "from_version": "", "sha_new": "", "sha_old": "",
              "confirm_seconds": 300, "requested_at": "", "starts": 0, "used_ms": 0, "reason": "" },
  "failed": { "version": "", "reason": "", "at": "" },
  "last": { "id": "", "origin": "", "state": "installed | error", "sha256": "", "target_version": "",
            "running_version": "", "message": "", "at": "" },
  "running": { "launcher_version": "", "launch_id": "", "pid": 0, "confirmed": false }
}
```

`update`, `failed`, `last` are absent when empty. Order for the agent: staged files, hand-off file, `pending.json` last. A `pending.json` found outside `idle` is deleted and logged.

Error messages are `token: plain words`. Refusal tokens: `signature_missing`, `signature_invalid`, `list_missing`, `entry_missing`, `hash_mismatch`, `too_large`, `unsafe_folder`, `version_unreadable`, `version_mismatch`, `version_not_newer`, `no_space`, `copy_failed`, `state_unreadable`, `download_failed` (agent only). Trial tokens: `swap_failed`, `start_failed`, `crashed`, `no_contact`, `not_stable`, `wrong_version`. The agent removes the token before it shows the text.

### 6.3 Launcher command line

| Command | Does |
|---|---|
| `run` | The service loop |
| `verify --dir D --agent-asset A --launcher-asset L --script-file F --script-asset S` | Signature and the three hashes |
| `version [--agent PATH]` | Own version, or the embedded version of an agent file |
| `check` | AD-009 on the installed folders; prints the offending path |
| `stage --dir D --agent-asset A [--installed PATH]` | AD-014; needs the launcher lock; prints `staged <id>` or `same` |
| `wait --id ID --timeout S` | Waits for `last.id` = ID |
| `wait --healthy --launcher-version V --timeout S` | Waits for a confirmed agent under launcher V |

Exit codes: 0 done; 1 internal or unsupported; 2 usage; 3 verification failed; 4 unsafe folder; 5 another launcher holds the lock; 6 older version refused; 10 rolled back; 11 refused; 12 timeout.

### 6.4 Server

- **Registration** (`DeviceRegistration`): `"self_update": {"supported": false, "reason": "no_launcher"}`. Linux agents omit it. `reason` is omitted when supported. Longer than 64 bytes or not in the list becomes `unknown`.
- **Device JSON:** `"manual_update": true`, `"manual_update_reason": "no_launcher"` (empty when not reported).
- **Agent versions:** each entry adds `"manual": n`; `count` stays the total.
- **Bulk update answer:** `{"sent", "queued", "skipped", "conflicts", "total", "manual"}`. Manual devices are counted first, whether online or not, and are not in `skipped`. `total` includes them.
- **Single `agent_update` for a manual device:** 422, no command created, also when offline. 409 stays for conflicts.

```json
{ "error": "This device cannot update its agent itself. Update it by hand with the install script of the new release.",
  "code": "manual_update", "reason": "no_launcher" }
```

### 6.5 Dashboard

- Manual device: the text "Manual update", the reason if known, and steps (download the script of the latest release, run it with `sudo` or as Administrator). No update button.
- Numbers are `count - manual`. If manual devices are outdated, "N manual update" stands beside the button, or alone when nothing is updatable.
- Toast: "3 sent, 2 skipped (manual update)". Shown also with 0 sent. Missing fields from an older server count as 0.

### 6.6 Assets and scripts

New assets: `riot-launcher-darwin-amd64`, `riot-launcher-darwin-arm64`, `riot-launcher-windows-amd64.exe`, `install-macos.sh`, `install-windows.ps1`. They come **last** in `checksums.txt`, in this order. The launcher is built with `-X main.version`.
Stamps: `@@RIOT_VERSION@@`, `@@SHA256_LAUNCHER_DARWIN_AMD64@@`, `@@SHA256_LAUNCHER_DARWIN_ARM64@@`, `@@SHA256_LAUNCHER_WINDOWS_AMD64@@`. A script refuses unless they are `x.y.z` and 64 hex characters.

| macOS | Windows | Meaning |
|---|---|---|
| `--server URL` | `-Server` | Required for a fresh install only |
| `--key K` | `-Key` | Registration key |
| `--bootstrap-key K` | `-BootstrapKey` | Enrollment key |
| `--fingerprint F` | `-Fingerprint` | Server certificate pin |
| `--asset-dir D` | `-AssetDir` | Use files already downloaded; same checks |

With an existing configuration, server and key parameters are ignored with one line. The script installs exactly its stamped version. It never prints a key.
Exit codes: 0 done or nothing to do; 1 failed, former state restored; 2 usage, missing input or rights; 3 verification failed; 4 unsafe folder; 6 older version; 7 failed and restore incomplete, with the manual step printed.
Limits: 5 minutes for downloads, 8 for `wait`, 2 for the rest. `install-backup/` lies beside the launcher folder and holds the old plist or task XML and the detected case.

### 6.7 Start entries

| | macOS plist | Windows task |
|---|---|---|
| Name | `com.riot.agent` | `rIOt agent` |
| Runs | `/opt/riot/bin/riot-launcher run` | `"C:\Program Files\riot\bin\riot-launcher.exe" run` |
| Account | root | SYSTEM, highest privileges, hidden |
| Restart | `RunAtLoad`, `KeepAlive` true, `ThrottleInterval` 10, `ExitTimeOut` 30 | boot trigger + one-minute repetition, `IgnoreNew`, no limit |
| Output | `/dev/null` (the launcher writes the logs) | none |

## 7. Sequences

**Automatic update.** (1) Agent finds N+1, sends `available`, downloads, verifies, stages. (2) Launcher checks and writes `accepted`, or `error` and nothing else changes. (3) Agent sends `started` and exits. (4) Launcher swaps and starts N+1. (5) N+1 registers and writes `confirm.json`. (6) After 60 s the launcher commits and writes `installed`. (7) N+1 sees it and sends `completed` once.

**Rollback.** Steps 1 to 4, then no valid confirmation. The launcher restores N, writes `error`, starts N. N registers, finds its hand-off and sends one `failed`.

**Move from today's layout.** (1) Checks of AD-013. (2) Create folders, `check`. (3) Save the old entry in `install-backup/`. (4) `stage --installed <old agent>`. (5) Write the new entry; stop the old agent; start the entry. (6) `wait --id`. (7) Success: delete old binary and backup. Failure: stop the entry, restore the old one, start it, remove the new layout, exit 1.

**Launcher upgrade.** (1) Checks; wait until the state is `idle`. (2) Same launcher and agent hash: exit 0 without a change. (3) Stop the entry, keep `riot-launcher.previous`, replace the launcher, `stage` if the agent is newer. (4) Start, `wait --healthy`, then `wait --id` if staged. (5) Failure: restore the previous launcher and start. A failed agent trial alone keeps the new launcher and exits 1.

**Fresh install.** As the move, without a former agent. On failure the entry and new files are removed; configuration stays.

## 8. Acceptance Criteria Mapping

Levels: U = Go unit, W = web unit, P = Postgres test, S = script test, E = end-to-end in CI (`test/e2e/selfupdate`, both systems).

| AC | Level and file | Proof |
|---|---|---|
| 001 | E `update_test.go`; U `agent/managed_update_test.go` | Automatic and command run; one `completed`, after commit |
| 002 | E `refuse_test.go`; U `launcher/preflight_test.go`, `agent/managed_update_test.go` | E: server sends a changed file, "failed" names the hash; changed staged file is refused by the launcher, same PID runs |
| 003 | E `refuse_test.go`; U `preflight_test.go` | List signed with a second test key |
| 004 | U `preflight_test.go`, `managed_update_test.go` | Four cases, four tokens |
| 005 | E `refuse_test.go`; U `trustpath/*_test.go` | Program folder, then parent, made writable while the agent runs |
| 006 | U `preflight_test.go`, `embedded_test.go` | Older, same, unreadable |
| 007 | U `preflight_test.go`, `managed_update_test.go` | Size, injected disk-full and copy errors; folder listing afterwards |
| 008 | U `loop_test.go`, `managed_update_test.go` | Second request in `ready` and `trial` |
| 009 | E `process_test.go`; U `loop_test.go` | Agent fixture exits 0, then 1 |
| 010 | E `process_test.go` | Kill launcher; count processes |
| 011 | E `rollback_test.go`; U `trial_test.go` | Crash fixture; starts and event text |
| 012 | E `rollback_test.go`; U `trial_test.go` | Silent fixture, 2-minute setting |
| 013 | U `trial_test.go` | Process starter returns an error three times |
| 014 | U `preflight_test.go`, `trial_test.go` | Refused before the swap; with that check bypassed by a test seam, `wrong_version` |
| 015 | U `trial_test.go`, fake clock | Exit 30 s after contact |
| 016 | E `process_test.go` | Kill during trial, good and bad version |
| 017 | U `crash_test.go` | Fault after every step of AD-005, then a new launcher |
| 018 | U `trial_test.go` | Pauses recorded, file unchanged |
| 019 | U `swap_test.go` | Three updates, folder listing |
| 020 | E `rollback_test.go`; U `managed_update_test.go` | Restart agent, no request or event; then N+2 |
| 021 | U `managed_update_test.go`, `trial_test.go` | Command retries; commit clears `failed` |
| 022 | U `swap_test.go`; E `rollback_test.go` | Hash of config and identity before and after |
| 023 | U `managed_update_test.go` | Command outbox shows one final error |
| 024 | U `managed_update_test.go` | Three checks, new Agent value between them |
| 025 | U `agent/launcher_mode_test.go` | Four checks, one log line, command text |
| 026 | U `models/self_update_capability_test.go`; P `db/device_self_update_pg_test.go`; U `launcher_mode_test.go` | Decision table; round trip |
| 027 | U `handlers/fleet_test.go`; W `AgentManagement.test.tsx`, `FleetOverview.manual.test.tsx` | 3 + 2 devices; only manual |
| 028 | W `DeviceDetail.manual.test.tsx`, `FleetOverview.manual.test.tsx`, `AgentManagement.test.tsx` | Both systems, steps, numbers |
| 029 | U `handlers/commands_manual_test.go` | 422, body, no command row |
| 030 | E `install_test.go` | Closed stdin; `check` returns 0 |
| 031 | E `install_test.go` | Today's layout built by the test |
| 032 | E `install_test.go` | Broken launcher; crash fixture as first agent |
| 033 | S `install_self_update_test.go`; E `install_test.go` | Four changed files and the repository script; folder and entry listing unchanged |
| 034 | E `install_test.go` | Second run: same PID, times, hashes; script killed after the new entry is written |
| 035 | S `install_self_update_test.go`; E `install_test.go` | Missing rights and address, older release; output searched for the key |
| 036 | E `install_test.go` | Launcher built with an older version |
| 037 | U `agent/config_test.go`, `managed_update_test.go` | Four values, one log line; switch off |
| 038 | E `uninstall_test.go`; U `launcher/uninstall_test.go` | Idle and trial; start entry run again |
| 039 | Existing suites | Unchanged; only the asset list of the packaging test grows |
| 040 | U `launcher/logs_test.go` | 50 MiB, restarts between |
| 041 | U `handlers/register_test.go`, `agent/register_test.go` | Old body accepted; new body with an old decoder |
| 042 | E `update_test.go` (macOS) | `xattr`, `codesign --verify` |
| 043 | U `test/e2e/guard/guard_test.go` | Guard refuses in each missing case |
| 044 | S `self_update_docs_test.go` | Headings and terms of FR-039 |

## 9. Error Handling

| Failure | Handling | Told to the operator |
|---|---|---|
| Any refusal before the swap | Status `error`, clean up, agent not stopped | One "failed" per version and token; command error |
| Trial failure | Rollback, version remembered | One "failed" with reason and both versions |
| Launcher gives no answer within 30 s after `pending.json` | Agent removes it and reports "the launcher did not answer" | As a refusal |
| Agent does not exit after `accepted` | Stopped after 120 s, update goes on | Log only |
| Status lost or written late | Written again from `last` | Reported once on the next start |
| Restored agent fails | Retried with the pause | Device offline alert, launcher log |
| Uninstall cannot remove the entry | Nothing is stopped or deleted | Error result |
| Manual device | 422 or `manual` count | Text of 6.4 |

## 10. Security Considerations

- **Forged server:** can offer only signed files, and only newer ones (AD-004). It cannot turn off a check.
- **Local user replaces a file:** folder checks before every swap; hash of the bytes written; hash again after the agent has exited.
- **Forged confirmation or request:** needs root or SYSTEM.
- **Links and reparse points:** refused for our files; state files are opened without following links.
- **Script:** private temp folder created with its final permissions; keys are never printed and go only into the configuration file. Keys given as parameters are visible to local administrators in the process list, as with `install.sh`.
- **Helpers** (`ls`, `launchctl`, `schtasks`) are run with absolute paths, fixed arguments and a fixed environment.
- **Capability from the agent** is untrusted: fixed list, length limit, no effect beyond offering or refusing an update.

## 11. Performance and Bounds

| Item | Bound |
|---|---|
| Agent file; list and signature | 64 MiB; 1 MiB each |
| Agent files on disk | current, previous, one staged or incoming |
| Logs | 5 MiB + one old file, for agent and launcher each |
| Starts per trial; pause | 3; 1 to 60 s |
| Confirmation; settle | 2 to 7 min; 60 s inside it |
| Preparation; launcher answer; agent exit | 5 min; 30 s; 120 s |
| Agent watch; script | 10 min; 15 min |
| State files | 1 each, overwritten, at most 64 KiB |

The idle launcher does one file check per second. Interruption in an update is agent exit plus start, normally under 30 s.

## 12. Implementation Notes

- Never run a real `riot-agent` or `riot-launcher run` on a developer machine. Unit tests use temp folders and a fake process starter.
- Use `a.processRunner()` for any process started in `internal/agent`; add no `sudo` literal there.
- Set `exec.Cmd.WaitDelay`, and `CREATE_NO_WINDOW` on Windows. Log pipes must never block the agent: a write error drops the line.
- Replace the plist by rename, so a power loss leaves either the old or the new entry.
- An old agent started by the launcher ignores the variables and the stdin end. Expect the kill after 20 s on Windows.
- Verifying on the runners before the rest is built: permissions of `/opt`, `C:\`, `C:\Program Files`, `C:\ProgramData`; launchd ending the process group; deleting a running task. These are known behaviour but were not tested for this document.
- Scripts contain no prompt command; PowerShell runs with `-NonInteractive`. Keep LF line endings in the `.sh` file.
- E2E runs only with `GITHUB_ACTIONS=true` and `RIOT_E2E_INSTALL=1`.

**Rollout:** server first (devices show "Manual update"), then run the script once per macOS and Windows machine. New agents also work with an old server, which ignores the field.

## 13. Definition of Done

- [ ] All components of Section 4; every AC of Section 8 has its test
- [ ] `go build ./...`, `go vet ./...`, `go test ./...` on Linux, macOS and Windows; web tests and type check
- [ ] Cross-build of agent and launcher for darwin/amd64, darwin/arm64 and windows/amd64
- [ ] Migration 000037 runs up and down; number checked against main before the merge
- [ ] Release workflow: launcher and scripts are signed, published and last in the list; embedded version readable in each macOS and Windows agent
- [ ] E2E jobs pass on both systems and are needed by the release job
- [ ] `TestEX7_`, power-path and packaging tests pass; no Linux test changed except the asset list
- [ ] README and CHANGELOG complete; no real host names or addresses

## 14. Deviations from the FRD

1. **FR-005, Windows ancestors:** "writable" means able to replace, remove or re-permission our path. Windows lets users create folders in `C:\` and `C:\ProgramData`, so the literal rule could never pass.
2. **FR-023, Linux agents** send no capability. FR-038 forbids Linux changes, and FR-024 gives the same result.
3. **AC-014, D-06:** an older genuine release is refused before it starts. This is stronger than asked; the trial check stays as a second layer.
4. **FR-020:** the agent sends exactly one `failed` event. The server's existing self-update tracking may also record its own `agent_self_update_failed` when the device returns on the old version. It stays, because changing it would touch Linux behaviour.
5. **AC-002:** changing the staged file between download and swap is proved at launcher level, because the gap is about one second. The complete path is proved with a changed download.

## 15. Residual Risks

- A good version is rolled back when the server is unreachable for the whole confirmation time (D-01).
- Deleting a device removes its record at once, so a failed uninstall is then visible only in the local agent log.
- If `launcher.json` is destroyed during a trial, the new version stays without confirmation. Atomic writes make this unlikely.
- Intel Macs and Windows editions other than the runner's are covered by unit tests only.

## 16. Open Points for the Owner

1. Accept deviations 1 and 4. Recommendation: accept both.
2. After the first green run, make both e2e jobs required checks on `main`. Without this, a failure does not block the merge (NFR-011).
3. End-to-end runs use real times and add an estimated 25 minutes per system to each pull request. Recommendation: run them only when agent, launcher, script or workflow files change, and always in the release.
