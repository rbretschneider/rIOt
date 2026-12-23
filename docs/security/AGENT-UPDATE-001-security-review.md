# Security Review Report

- **Story ID:** AGENT-UPDATE-001
- **Reviewer:** Security Researcher Agent
- **Date:** 2026-12-16
- **Verdict:** APPROVE WITH CONDITIONS
- **Reviewed:** FRD and ADD (drafts of 2026-12-16), code at 9e4a224: `internal/agent` (updater, hand-off, commands, agent, config, cmdstate), `cmd/riot-agent`, `cmd/riot-agent-apply`, `internal/releasekey`, server handlers (registration, commands, fleet), `updates/checker.go`, `ci.yml`, `release.yml`, `install.sh`

The design is sound: no CRITICAL finding and no change of architecture. Three HIGH findings concern the install scripts and the Windows data folder. They must be fixed as part of the implementation, and QA must verify them. MEDIUM findings must be fixed before QA sign-off.

**Developers:** A = launcher and agent, B = server and web, C = scripts and CI.

**How facts were checked.** Default Windows permissions were read with `icacls` on one Windows 11 machine. Agents were cross-built (never run) and their build information was read with `go version -m`. Statements about macOS come from its documented behaviour, not from a test. C must confirm them on the CI runner.

## 1. Threat Model

**Assets:** code execution as root or SYSTEM; the release key as the only trust anchor; `agent.yaml` (it selects the server and can enable the host terminal, so control of it equals root or SYSTEM); device and registration keys; a working agent.

| Actor | Can do |
|---|---|
| Ordinary local user | Create folders in `C:\` and `C:\ProgramData`; own `/usr/local` on an Intel Mac with Homebrew; fill the disk; read process arguments on macOS |
| Forged or compromised server | Choose versions, URLs and commands; accept or refuse registrations |
| Network attacker | Block or delay traffic; change content where TLS is not used |
| Author of a pull request from a fork | Run code in the CI jobs |

**New attack surface:** two scripts run as root or Administrator, the launcher and its command line, the launcher folder, the logs, one registration field, and a CI workflow that runs as root.

## 2. Findings

### HIGH

#### SEC-001: A data folder created in advance by an ordinary user is trusted on Windows
- **Location:** AD-003, AD-009 (ancestor rule), AD-013, AD-014, section 7. **Developer:** A and C
- **Cause:** Users may create folders in `C:\ProgramData` (confirmed: `BUILTIN\Users:(CI)(WD,AD,WEA,WA)`). `%ProgramData%\riot` is only an *ancestor* of the launcher folder, so AD-009 allows others to create items in it. The ADD also does not say what the script does with a folder that already exists, and FR-031 keeps an existing configuration.
- **Attack:**
  1. Before the first install, a user creates `C:\ProgramData\riot` with an `agent.yaml` that names the attacker's server and enables the host terminal. Or the user adds `install-backup\` with a task XML.
  2. The script sets safe permissions on the folder and keeps "the existing configuration", or restores "the old task".
  3. The attacker has a SYSTEM shell.
- **Required change:**
  1. (A) `%ProgramData%\riot` and `C:\Program Files\riot` follow the strict rule for our own folders, not the ancestor rule. The same holds for `launcher`, `staged`, `logs`, `install-backup` and every direct entry of `%ProgramData%\riot` (owner, permissions, no reparse point).
  2. (A) `check` gets a mode for use before the install: a missing item is fine, an existing item must pass.
  3. (C) The script runs this check right after `verify`, before it reads or uses `agent.yaml` or `install-backup`, and before it creates anything. If it fails: exit 4, no change. It must **never** repair the owner or permissions of an existing folder. The message tells the operator to inspect the folder and to move it away.
  4. (C) New folders are created with their final owner and protected DACL in the create call, using SIDs and not account names. "Already exists" is an error at that point. The full `check` runs again before any file is written into them.
- **Test:** Pre-created folder owned by a user; folder with inherited default permissions; planted `install-backup`. Each gives exit 4 and an unchanged machine.

#### SEC-002: The scripts can run another user's programs as root
- **Location:** AD-013, section 6.6, section 10 (absolute paths are promised for the launcher's helpers only). **Developer:** C, and B for the dashboard text
- **Attack:** macOS `sudo` sets no safe `PATH` by default. On a Mac with Homebrew, `/usr/local/bin` or `/opt/homebrew/bin` often comes first and belongs to an ordinary user. That user places a program named `curl`, `shasum` or `launchctl` there. The operator runs the script with `sudo`, and the program runs as root before any check. On Windows, `PATH`, `PSModulePath` and a PowerShell profile have the same effect.
- **Required change:**
  1. macOS: first line `#!/bin/bash -p`. The first statements set `PATH=/usr/bin:/bin:/usr/sbin:/sbin`, `LC_ALL=C` and `umask 077`, and unset `TMPDIR`, `CDPATH` and `CURL_HOME`. `curl` runs with `-q` and HTTPS only, also after redirects.
  2. Windows: set `PSModulePath` to the module folder of `$PSHOME` before the first cmdlet that loads a module. Call system programs by absolute path from the system folder API. Take Program Files and ProgramData from the known-folder API, not from environment variables. (A) does the same in the launcher and passes the resulting `PROGRAMDATA` to the agent. Never call `Set-ExecutionPolicy`.
  3. Both: all work is in one function that is called in the last line, so a cut or changed file does not run in part.
  4. README and dashboard give the exact commands: `sudo /bin/bash ./install-macos.sh` and `powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File .\install-windows.ps1`. They say to download into the operator's own folder, not a shared one. The link is a fixed HTTPS address of the release page.
- **Test:** A fake `curl` and `shasum` first in `PATH`, and a fake module first in `PSModulePath`. None is executed.

#### SEC-003: The private temp folder can be exchanged between check and use
- **Location:** AD-013, `--asset-dir` / `-AssetDir`. **Developer:** C
- **Attack:** The temp folder is private, but its parent may not be. An inherited `TMPDIR`, or `%TEMP%`, belongs to an ordinary account. The owner of the parent renames our folder after the launcher's hash was compared and puts an own folder in its place. The script then runs the attacker's `riot-launcher` as root. With `--asset-dir` it is easier: the file is replaced between the hash check and its use.
- **Required change:**
  1. The temp folder is created where only root or Administrators can create or rename: `/private/var/root/riot-install.<random>` (0700) and `C:\Program Files\riot-install-<random>`. Never use `TMPDIR`, `TEMP` or `TMP`. An existing folder of that name is an error.
  2. Files from `--asset-dir` are copied into this folder first. Hash check, `verify`, `stage` and installation use only the copies.
  3. The folder is removed at every exit. A later run removes leftovers with this name pattern, so killed runs do not fill the disk.
- **Test:** `TMPDIR` / `TEMP` set to a folder of another user is not used. Asset files changed after the copy have no effect.

### MEDIUM

#### SEC-004: The move copies an unchecked old agent into the trusted folder
- **Location:** AD-014 (`stage --installed`). **Developer:** A and C
- **Attack:** On an Intel Mac with Homebrew, a user replaces `/usr/local/bin/riot-agent`. The script copies it to `/opt/riot/bin` as current and later as previous. If the trial fails, for example because the user blocks the network, the attacker's file runs as root from a folder that now passes every check. If the path is a link to a file only root may read, the copy (0755) also discloses that file.
- **Required change:**
  1. `stage --installed` opens the file without following links, requires a regular file within 64 MiB, and applies the strict rule to the file and the AD-009 checks to all its ancestors.
  2. If this fails, the file is **not** copied. The move goes on as "without a former agent". The way back is then only the old start entry with the old file at its old place, as today. The script prints one warning.
- **Test:** Old agent in a user-writable folder, and as a link: never copied; a failed trial starts the former entry again.

#### SEC-005: Rollback can be blocked by a full disk and has undefined cases
- **Location:** AD-005 steps 10 and 14 to 17, crash table, fresh install. **Developer:** A
- **Attack:** An ordinary user fills the disk during a trial. Step 16 needs up to 64 MiB for a copy, and step 10 needs to store the start count. The device stays on the bad version, or the limit of 3 starts is lost. In addition, the step that uses the previous file does not check its hash, and a fresh install has no previous file at all.
- **Required change:**
  1. Rollback checks that the previous file has the hash `sha_old`, then **renames** it over current. No copy and no free space are needed, and current is never missing. The next swap creates a new previous file.
  2. If the start count cannot be stored during a trial, the new version is not started and the launcher rolls back. A failed state write never stops the rollback. It is repeated later.
  3. Without a valid previous file (fresh install, or SEC-004), no other file is ever restored. The trial ends as `error`, the limited restart pause applies, and the script decides what happens.
- **Test:** Fault injection "no space" at every state write and at rollback; wrong hash of previous; no previous.

#### SEC-006: Log and configuration folders are not checked on macOS
- **Location:** AD-009 ("Checked"), NFR-001. **Developer:** A
- **Attack:** Other software makes `/var/log` writable for a group. A member replaces `/var/log/riot` with a link. The launcher, as root, then creates, renames and overwrites `agent.log` and `agent.log.1` in a folder of the attacker's choice, with partly chosen content. `/etc/riot` selects the server and can enable the host terminal, but is not checked either.
- **Required change:**
  1. The check covers the log folder and the configuration folder with their ancestors, on both systems.
  2. An unsafe log folder means that log lines are dropped, the capability is `unsafe_folder`, and the agent still runs.
  3. Log files are opened without following links, must be regular files, and are created with mode 0600. Rotation repeats these checks.
- **Test:** Log folder as a link, log file as a link, group-writable parent: nothing is written outside.

#### SEC-007: The macOS permission check can miss an access list
- **Location:** AD-009 (`/bin/ls -lde`). **Developer:** A
- **Cause:** `ls` shows `@` instead of `+` when a file has extended attributes *and* an access list. A parser that looks for `+` reports such a folder as safe, although an `allow ... write` entry exists.
- **Attack:** A folder has an access list entry that lets a user add or delete files, plus any extended attribute. The check passes, and the user replaces the agent.
- **Required change:**
  1. Ignore the flag character and always read the lines after the first. Every line must match the known form. Any other line, output on stderr or an exit code other than 0 means unsafe.
  2. Write-like rights are at least: `write`, `append`, `add_file`, `add_subdirectory`, `delete`, `delete_child`, `writeattr`, `writeextattr`, `writesecurity`, `chown`. An unknown right in an `allow` entry is unsafe. Inherit-only entries count on our own folders.
  3. When an ancestor is a link, check the folder that holds the link **and** every component of the resolved target.
- **Test:** Parser cases for `@` with an access list, unknown right and unknown line; one real case with `chmod +a` and `xattr` on the CI runner.

#### SEC-008: Keys given as arguments are visible to every local user on macOS
- **Location:** ADD section 10 ("visible to local administrators"), section 6.6, NFR-002. **Developer:** C
- **Attack:** On macOS any user can read the arguments of root's processes with `ps`. The script runs for up to 15 minutes. The key is also kept in the shell history and the `sudo` log. With the registration key the user can register false devices. With an unused bootstrap key the user can obtain a client certificate.
- **Required change:**
  1. Add `--key-file` and `--bootstrap-key-file` (`-KeyFile`, `-BootstrapKeyFile`). README and dashboard show only these. The direct parameters may stay, with a warning in the README.
  2. The script never passes a key to another program as an argument or an environment variable, and never enables command tracing.
  3. Refuse a server address, key or fingerprint that contains a control character, a quote or a backslash, so that nothing can add lines to `agent.yaml`.
  4. The ADD statement is corrected with the implementation.
- **Test:** Process arguments sampled during the install and all output contain no key; a key with a line break is refused.

#### SEC-009: The test key and the CI token need a hard border to the release
- **Location:** AD-015, `e2e-selfupdate.yml`, `release.yml`. **Developer:** C
- **Attack:** (a) A later change to the build flags, or a reused build output, puts a launcher with the test key into a release. Everyone who knows that key then controls each device where it is installed. `riot-signer verify` does not notice, because it tests the key in the source and not the key in the binaries. (b) `release.yml` grants `contents: write` and `packages: write` to all its jobs. The end-to-end job would receive them while it runs test code as root.
- **Required change:**
  1. Before signing, the release job reads the build information of every agent, helper and launcher. It fails if `-ldflags` contains `releasekey`, or if an agent or launcher for macOS or Windows does not contain exactly one `-X main.version=` with the released version. A text search for the committed key is **not** sufficient: in a test build with another key the committed key was still found in the file.
  2. The release job builds everything itself and takes no artifact or cache of built files from the test jobs. It compares the stamped launcher hashes with the final files. Order: build, stamp, checksum, sign, verify.
  3. The called workflow and its calling jobs have `permissions: contents: read`, no `secrets: inherit` and no named secret. Checkout uses `persist-credentials: false`. The trigger is `pull_request`, never `pull_request_target`. Only GitHub-hosted runners are used.
  4. The test key pair is created in the job and is not committed.
- **Test:** The assertion step is run against a build with a test key and fails.

### LOW

#### SEC-010: Exact rules for the embedded version
- **Developer:** A. **Location:** AD-004
- **Attack:** None for an outsider, because the file is signed. A wrong build or a trusted but wrong input would weaken the downgrade protection without notice.
- **Required change:** Parse the same bytes in memory that were verified, after signature and hash, never the file by path. Require exactly one `-X main.version=` in the form `x.y.z`. Zero, several or another form is `version_unreadable`. A parser panic is a refusal. "Running version" means the embedded version of the *current file*, not `from_version` in `pending.json`.

#### SEC-011: The seam that skips the version check must not exist in production code
- **Developer:** A. **Location:** AC-014 test ("with that check bypassed by a test seam"), AD-015
- **Attack:** An exported option to skip a check can be set by a later change in `cmd/riot-launcher`, and an old signed release is then accepted.
- **Required change:** Seams that skip a check are unexported and are set only from `_test.go` files. The struct passed by `cmd/riot-launcher` has only paths, limits and times. A test asserts the production values.

#### SEC-012: Uninstall during the move can be undone by the script
- **Developer:** A and C. **Location:** AD-011, AD-014
- **Attack:** The operator removes a suspicious device from the dashboard during its first trial. `wait` fails, and the script restores the old entry and starts the old agent.
- **Required change:** Uninstall also removes `install-backup` and the old agent file. `wait` reports "uninstalled" with its own exit code. The script then restores nothing and exits non-zero with that reason.

## 3. Checked and Found Sound

- **Forged server:** cannot supply code, choose a key, or turn off a check. A genuine older release is refused before it starts; a file for another system fails the exact name match. The version is present in cross-built macOS and Windows agents.
- **Rollback as denial of service:** a server or network attacker can make a good version fail for one trial. The result is visible as "failed", the next release is tried, and the disk use stays bounded (D-01, accepted). Repeated commands from a forged server only harm monitoring that this server already controls.
- **Check and use inside the launcher:** verified bytes in memory are the bytes written; the incoming file is hashed again after the agent has ended; with the folder rules met, only root or SYSTEM can act in between.
- **Windows rights:** owner, missing DACL, generic rights, `DELETE_CHILD`, unknown entry types and reparse points are covered. The defaults of `C:\`, `C:\ProgramData` and `C:\Program Files` pass the ancestor rule. The right to write attributes on `C:\ProgramData` does not allow a redirect, because a folder that is not empty cannot become a junction. Another hard link to a file has the same permissions and gives no new right.
- **macOS `/opt` and `/opt/riot`:** only root can create them on a stock system; a writable one is refused.
- **Files, launch ID, environment, stdin, lock, job object:** forging them needs root or SYSTEM; the launch ID is correctly not treated as a secret; no variable or flag weakens a check.
- **Uninstall request:** same trust as `agent_uninstall` on Linux today. The order (entry first) is right.
- **Order in the script:** stamped hash before the first run of the launcher, then signature. Publishing the launcher last keeps old agents correct.
- **Server and web (B):** the capability is written only after the existing proof of the device, comes from a fixed list, and affects only that device. `agent_update` is created only in the two named handlers. The 422 answer discloses nothing new. No separate condition for B except the texts in SEC-002 and SEC-008.
- **Start entries:** fixed, quoted paths in locations that only root or Administrators can change. No new dependency: `golang.org/x/sys` is already in use at this version.
- **Accepted deviations:** 1 (Windows ancestors) is acceptable **with SEC-001**. 3 is better than the requirement.

## 4. Verdict

**APPROVE WITH CONDITIONS.** Implementation may start. SEC-001 to SEC-003 are part of the first implementation of the scripts and of `trustpath`. SEC-004 to SEC-009 must be complete before QA sign-off. SEC-010 to SEC-012 are small and belong in the same change. QA verifies each condition with the test named in it.
