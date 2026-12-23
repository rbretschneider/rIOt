# OS maintenance and bounded recovery

MAINT-RECOVERY-001 runs supported apt patching in an independent root service, with a fixed operation list and durable results. The agent requests and observes work; it cannot supply a root command, package list, repository, environment, service name or output path. Existing authenticated command dispatch and `commands.allow_patching: true` remain required.

This feature is unreleased until a release containing the new assets is published. **v2.72.0 does not include the worker.** Do not run the new installer against that release. QA passed with notes against `e12436a`; a real-systemd smoke test below remains a production rollout gate.

## Supported hosts and prerequisites

The detached path requires Linux, apt 2+, systemd 241+ and sudo 1.9.10+. The root installer also requires preinstalled Python 3 with standard-library `fcntl` for native package locks, plus either OpenSSL 3 or Python 3 with `cryptography` for release verification. It requires the existing system tools including `visudo`, `flock` and `systemd-analyze`. Distribution names alone do not establish compatibility.

The installer does not install apt/pip prerequisites or run an implicit package transaction, except `dbus`: when `/run/dbus/system_bus_socket` is missing it installs `dbus` (apt or dnf) and starts `dbus.socket` after release verification and before taking the native package locks, refusing the install if that fails. The agent checks the maintenance unit with unprivileged `systemctl`, which needs the system bus; root-run checks use systemd's private socket and cannot detect its absence. Without it every host action is refused with `cannot inspect riot-maintenance.service: D-Bus system bus unavailable`, and `doctor` reports the missing socket. Arrange missing prerequisites through a separate reviewed administrator operation. An unsupported or missing privileged setup refuses apt maintenance; monitoring can continue. DNF keeps its existing inline update/hold behavior and does not gain detached apt recovery. macOS and Windows gain no apt-specific privileges.

## Modes and fixed transaction

The existing `os_update` command accepts these apt modes:

| Mode | Behavior after clean recovery checks |
|---|---|
| `full` (default) | Refresh indexes, then guarded `dist-upgrade`, then one more refresh if apt configuration changed during the upgrade, or, on a run with an extra updater, during the upgrade or the updater step (see [Post-run refresh](#post-run-package-list-refresh)) |
| `security` | Refresh indexes, then guarded `upgrade`, then the same conditional refresh; this retains conservative upgrade behavior and **does not select security origins only** |
| `repair` | Finish after configuration/dependency verification; no refresh, general upgrade, managed-hold release or automatic reboot |

Each run first configures interrupted packages using fixed noninteractive conffile options, then checks `dpkg --audit` and `apt-get check`. A nonempty audit is failure even when dpkg exits zero. Unresolved configuration/dependencies permit **one** `--fix-broken install` with no package operands and `--no-remove`, followed by one configure/audit/check verification. Failure stops the run. A dependency missing from the existing indexes/cache may need administrator review; the worker does not loop through refresh and repair.

Only clean full/security runs proceed to refresh and upgrade, followed by final audit/check. Every mutating apt invocation uses `--no-remove`, a 120-second native lock timeout, zero acquisition retries and the fixed conffile policy. Removal-required plans, authentication/repository failures, held dependency conflicts and failing package scripts stop without force, removal, downgrade, insecure-repository or force-unlock fallback. Native package locks are never deleted.

Package tools run with null input, working directory `/` and a replaced environment: fixed system PATH, root HOME, C locale, noninteractive debconf and `NEEDRESTART_MODE=l`. Caller environment and apt options are not forwarded. Root-managed apt configuration, repositories and package scripts remain trusted local policy.

The worker has a 30-minute transaction budget, SIGTERM with 90-second process-tree grace, and a separate two-minute hold-cleanup budget. The service has a 35-minute runtime backstop and 90-second stop timeout. Forced interruption reports uncertain package state rather than success. These bounds are not an atomic rollback promise.

A host that opted in to an extra updater (DietPi) gets longer bounds for runs that include it. See [Extra updaters (DietPi)](#extra-updaters-dietpi). Every other host keeps the bounds in this section.

## Post-run package list refresh

PATCH-FLOW-001 adds one conditional step to `full` and `security` runs. A package postinst can rewrite apt configuration after the run's refresh step. The lists then no longer match the configuration, and `apt list --upgradable` reports packages that do not exist.

The worker takes a fingerprint (path, modification time, size) of the files apt reads, immediately before its refresh. These are `/etc/apt/sources.list`, `*.list` and `*.sources` in `sources.list.d`, and the apt-readable files in `preferences.d`. It takes a second fingerprint when the post-run check runs. At most 1,000 directory entries are examined per fingerprint, and only metadata is read.

When the check runs depends on the run:

- **Runs without extra updaters** (request version 1) check once, after the upgrade and final verification. The first table below applies.
- **Runs with extra updaters** (request version 2: the agent asked for DietPi) check once, after the extra-updater step, as described in [Runs with extra updaters](#runs-with-extra-updaters). This applies even when the updater was later skipped.

The extra refresh never changes the exit code or marks the record interrupted. The argv is the one already allowed to the worker, so `install.sh` and sudoers are unchanged. The request and record formats are unchanged: a new agent works with an old helper, and an old agent works with a new helper.

### Runs without extra updaters

| Condition | Behavior |
|---|---|
| Fingerprints equal | No extra refresh. |
| Fingerprints differ, or either could not be read | One extra `/usr/bin/apt-get -o Acquire::Retries=0 update`, with a 5-minute limit. Its output is appended to the run output after a `[post_refresh]` line, within the 256 KiB bound. The record phase is `post_refresh`. |
| Fewer than 7 minutes left of the 30-minute worker budget | The extra refresh is skipped. The summary ends with `post-run package list refresh skipped: worker time budget nearly exhausted`. |
| The record cannot be saved before the extra refresh | Skipped, with `post-run package list refresh skipped: state not persisted`. |
| The extra refresh fails | The outcome stays `success`. The summary ends with `post-run package list refresh failed: <error>`. |
| Upgrade or verification failed | No extra refresh. The failure outcome stands. |
| `repair` mode | No fingerprint and no refresh. |

The 7-minute threshold keeps the worker budget from expiring during the refresh. These runs behave exactly as before DIETPI-REFRESH-001.

### Runs with extra updaters

DIETPI-REFRESH-001 moves the check for these runs. Before it, the check ran at the end of the apt part, before DietPi. A DietPi update can rewrite apt configuration, for example `/etc/apt/preferences.d/dietpi-raspberrypi` on a Raspberry Pi. The lists then no longer matched, and the host showed "Lists out of date" after every DietPi patch.

Now the worker takes the baseline fingerprint before its own refresh, as always. It compares against it once, after every present updater's step has ended and after the managed holds are restored. A change made by the apt upgrade or by an updater triggers the same single refresh.

**When the refresh runs.**

| Condition | Behavior |
|---|---|
| Fingerprints equal | No refresh, no note. The record is the same as a run without the check. |
| Fingerprints differ, or either could not be read | One extra `apt-get update`, with the same argv and 5-minute limit as above. The record phase `post_refresh` follows `extra_run:<id>`. The `[post_refresh]` output section follows the `[extra:<id>]` section. |
| No updater is present, or every updater was skipped | The check still runs, because the apt upgrade can also change the configuration. |
| An updater `failed`, `timed_out` or was `skipped` for any reason | The check still runs. The updater result and the run outcome do not change. |
| The upgrade or verification failed after the run's own refresh succeeded | The check still runs. Runs without extra updaters do not refresh in this case. |
| The run's own refresh never ran or failed | No refresh and no note. The lists were not refreshed in this run, so there is no baseline to compare with. |
| The apt part or any updater was `interrupted`, or the service is stopping | No refresh and no note. The worker does no further package work after an interruption. |

The run still makes at most one extra refresh, and `repair` mode makes none.

**Time basis.** The refresh starts only when at least 7 minutes of its time basis remain. Exactly 7 minutes is enough. The worker checks the basis on its own clock and on the real deadline of the context that would end the process. The basis depends on whether the worker has verified the service backstop in this run:

| Backstop verified in this run | Basis | Why |
|---|---|---|
| Yes: a present updater passed gate 6 in [What the step does](#what-the-step-does), meaning the worker read the unit as root, found no mount sandbox and found a backstop of at least 83 minutes 30 seconds | 80 minutes from the start of the run | systemd will not kill the service before then |
| No: no updater is present, an updater was refused at gates 1 to 5, the unit could not be read, the unit has a mount sandbox, or its backstop is below 83 minutes 30 seconds | 30 minutes from the start of the run | The worker cannot prove that more than the base 35-minute backstop is in force |

The refresh's 5-minute limit never reaches past the basis. On a run with the 30-minute basis, a refresh is skipped when the upgrade ended after about minute 23. The run's summary then ends with `post-run package list refresh skipped: worker time budget nearly exhausted`, and the host keeps showing "Lists out of date" until the next refresh. A run that used the extended time, for example a long wait before DietPi, has the 80-minute basis. A DietPi run that leaves under 7 minutes of it also skips the refresh with that note.

**Notes.** A skipped or failed refresh never changes the outcome or the exit code. The note is added to the apt result line, which is the second line of the summary:

| Run | Apt result line |
|---|---|
| Apt succeeded | `Package state verified; maintenance completed; <note>` (the usual success text, then the note) |
| Apt failed | The apt failure text (at most 1,500 bytes), then `; <note>` |
| Apt interrupted | Never a note |

The notes are `post-run package list refresh skipped: worker time budget nearly exhausted`, `post-run package list refresh skipped: state not persisted` and `post-run package list refresh failed: <error>`. The error is at most 200 bytes of runner error text. That text can contain line breaks, so **a note can span several lines, and line 3 of the summary is not always the first updater detail line.** Do not write a parser that assumes it. The dashboard classifies a run from line 1 and from the start of line 2, so a note never makes a run look less alarming.

**Bounds.** One refresh per run, lasting at most 5 minutes plus the 90-second process grace. The run ends within 80 minutes when the backstop was verified, otherwise within 30 minutes. The output stays within 256 KiB, a note is at most 240 bytes and the summary is at most 4,096 bytes.

**Deploy.** The fix lives in `riot-maintenance`, so it reaches a device only when the matching release's `install.sh` is re-run as root on that host. An agent-only or server-only update does not change it. A device with the old helper keeps the old behavior. After the re-run, check on the next DietPi patch of that host:

1. The run output has a `[post_refresh]` section after the DietPi section. This appears only when DietPi changed the apt configuration in that run.
2. The agent's next updates report shows the package lists as fresh, and the "Lists out of date" label is gone.

Without a configuration change, no `[post_refresh]` section is expected.

### The lists stamp and deployment

After every complete refresh, the worker also sets the modification time of `/var/lib/apt/lists` to the current time. A refresh that downloads nothing leaves that time unchanged, and the agent compares apt configuration times with it. The worker opens the path with `O_NOFOLLOW|O_DIRECTORY`, requires a directory owned by root, and changes the time on that open descriptor. It changes nothing else. On failure, the run output gets a `[lists_stamp]` line and the run carries on.

### A failed refresh does not make the lists look new

`apt-get update` exits 0 after a partial failure, for example when one repository is unreachable, and it moves the list age anyway. The agent reports the later of two times: `/var/lib/apt/lists` and `/var/lib/apt/periodic/update-success-stamp`, which apt's own success hook touches even when the update failed. PATCH-DASH-001 therefore scans the output of **every** refresh of a `full` or `security` run, the run's own and the post-run one, and treats it as failed when:

- the command failed or was interrupted, or its output was cut at 256 KiB (a marker could be in the cut part), or
- a line starts with `Err:`, `E:`, `Error:`, `W: Failed to fetch`, `W: Some index files failed`, `W: An error occurred during the signature verification`, or the `Warning: ...` form of those three. apt 3 prints `Warning:` and `Error:` when a host sets `APT::Output-Version "30"`.

Before each refresh the worker reads both times. When the refresh failed it does not stamp, puts both times back, and adds one line to the run output: `[lists_stamp] a package list failed; list age not reset`. If the success stamp did not exist before and apt created it, it gets the earlier directory time. If the times cannot be read or put back, the output says so (`[lists_stamp] could not put the list age back: ...`). The refresh command, the outcome, the exit code and the summary do not change: Patch everything still upgrades what it can.

The times are read and set through descriptors opened without following links, after an owner check, like the stamp above. They are bounded: two files, no retries, no new privilege.

What this means for a host: with one repository that stays unreachable, the list age the agent reports keeps growing instead of being reset to now, although Patch everything still works. rIOt cannot know what that repository offers, so it no longer pretends to. What remains: a partly failed refresh by another program, such as `apt-daily` or a hand-run `apt-get update`, can still move these times.

This behavior reaches a device only when a matching release's `install.sh` is re-run as root. Agent-only updates do not refresh the worker. See [Manual patch and reboot](../../README.md#manual-patch-and-reboot) for how the agent reads the result.

## Extra updaters (DietPi)

EXTRA-UPD-001 adds a generic "extra updater" step to the OS patch flow. An extra updater is a platform updater that works outside apt. DietPi is the only one today. DietPi's own `dietpi-update` upgrades DietPi itself, which apt cannot do.

The step is opt-in per host. A host that has not opted in behaves exactly as described in the sections above. The per-server steps for the fleet are in the [README](../../README.md#dietpi-updates).

### What the step does

- The step runs inside the root worker `riot-maintenance`, in the same service start as apt. The agent never runs DietPi.
- It runs after apt: after the upgrade, the final verification and the restoration of rIOt's managed holds. The run's one post-run package list refresh follows the step, so it also covers apt configuration that DietPi rewrote (see [Runs with extra updaters](#runs-with-extra-updaters)).
- It runs `/boot/dietpi/dietpi-update 1`, with null input, a fixed environment and working directory `/`. Neither the agent nor the server can supply an argument, environment value or path.
- It runs only in the `full` and `security` modes. It never runs in `repair` mode.
- It runs at most once per command. Redelivery, an agent restart or recovery of an interrupted run never starts it again.
- It never runs when the apt part did not succeed, including a failed hold restoration. The result then says `skipped (apt_not_successful)`.
- A refusal before it starts never fails a good apt run. See [Results and truthful outcomes](#results-and-truthful-outcomes).
- It never reboots the host. See [Reboots](#reboots-and-the-extra-updater-step).

The root worker starts the step only when every gate below passes. The first gate that fails decides the result, and DietPi is not started.

1. The apt part succeeded.
2. The agent asked for it, and the root policy file lists it.
3. A fresh read of DietPi's state says an update is waiting.
4. The update source is the default owner (see [Update source rule](#update-source-rule)).
5. DietPi's files pass the root trust walk (see [The root trust rule](#the-root-trust-rule-and-vartmpdietpi)).
6. The service really has the 85-minute backstop and no mount sandbox.
7. At least 47 minutes 30 seconds of the worker's 80-minute budget remain.
8. DietPi was not started in the last 60 minutes.
9. No other DietPi program runs and the dpkg lock is free. The worker waits up to 5 minutes for this.

After the gates pass, the launcher gives the step a private `/tmp` and a private `/run/dietpi`, and proves both. If it cannot, DietPi is not started and the result says `skipped (tmp_not_private)`, `skipped (rundir_not_private)` or `skipped (mount_propagation_unverified)`. See [How the step is isolated](#how-the-step-is-isolated).

### Opt in

Both sides must agree. The agent side alone never runs a root updater.

1. **Agent side.** Add `dietpi` to `commands.allow_extra_updaters` in `/etc/riot/agent.yaml`. Also keep `commands.allow_patching: true`:

   ```yaml
   commands:
     allow_patching: true
     allow_extra_updaters: [dietpi]
   ```

   Write the list in flow style with plain lowercase names, as above, or as a block list of plain names. The installer reads the file as untrusted input. A quoted name, a scalar, a list under another section or a file it cannot parse counts as "no updaters". An identifier the agent does not implement is ignored, with one warning in the agent log per config load.

2. **Root side.** Re-run `install.sh` as root, with the existing server URL and without `--bootstrap-key`. The installer derives the root opt-in from the final agent config. It records `dietpi` only when the list contains it and DietPi is present on the host. On a fresh install on a DietPi host it asks `Allow rIOt to apply DietPi updates during OS patching?` with the default no.

The installer writes two root-owned files and prints one line that says what it decided:

| File | Content |
|---|---|
| `/etc/riot-maintenance/extra-updaters.json` | `{"version":1,"extra_updaters":["dietpi"]}` when opted in, or an empty list when revoked. At most 512 bytes. Mode 0644, owned by root, outside the `riot`-owned `/etc/riot` |
| `/etc/systemd/system/riot-maintenance.service.d/50-riot-extra-updaters.conf` | `[Service]` and `RuntimeMaxSec=85min` when opted in, `35min` when revoked. It sets nothing else |

The write order is fixed. On opt-in, the installer writes the drop-in, reloads systemd and checks the effective `RuntimeMaxUSec` is `1h 25min`. It checks that `PrivateTmp` is `no` and `MountFlags` is empty. Only then does it write the policy file. A non-empty policy therefore always means an extended service. The installer prints `==> DietPi updates: root-side opt-in recorded (/etc/riot-maintenance/extra-updaters.json); maintenance backstop 85min`. Read this line on every re-run.

`/etc/riot/agent.yaml` belongs to the `riot` user. A compromised agent could add `dietpi` there, and your next root re-run would record the opt-in. The `==> DietPi updates:` line is the check. The effect is bounded: a run needs an update that is pending from the default `MichaIng` source, and the worker starts DietPi at most once per 60 minutes.

No sudoers line is added. The sudoers file stays byte-identical. The installer refuses, before it changes anything, when `dietpi` is listed on a host that cannot use the detached maintenance path (it needs apt 2+, systemd 241+, sudo 1.9.10+ and Python 3). A listed `dietpi` on a host without DietPi records nothing and prints that.

### Revoke the opt-in

To revoke, remove `dietpi` from `commands.allow_extra_updaters` (or set the list to `[]`), then re-run `install.sh` as root. The installer writes the policy `[]` first, then sets the drop-in to `35min`, reloads and verifies. It prints `==> DietPi updates: root-side opt-in revoked`. It deletes no file. Until you re-run the installer, the root side still lists `dietpi`. The agent stops asking for DietPi once it restarts with the new config, so no DietPi step runs after that restart.

### Bounds

The bounds are strictly nested, so each outer limit outlasts the inner ones.

| Bound | Value |
|---|---|
| DietPi step limit | 40 minutes. At the limit the process group gets SIGTERM, then SIGKILL after 90 seconds |
| Wait for a busy DietPi program or the dpkg lock, before the step | At most 5 minutes, polled every 5 seconds |
| Launcher setup | At most 10 seconds |
| Start threshold | At least 47 minutes 30 seconds of the worker budget left |
| Apt part | 30 minutes plus 2 minutes of cleanup, as before |
| Worker overall budget | 80 minutes |
| Service backstop (`RuntimeMaxSec`) | 85 minutes. The worker refuses the step unless the effective value is at least 83 minutes 30 seconds |
| Agent hard maximum | 88 minutes |
| Command deadline | 95 minutes |
| Minimum between two DietPi starts | 60 minutes |

These longer bounds apply only when the server stamps the command with `extra_updater_budget`. The server stamps an `os_update` when all of these hold:

- the mode is not `repair`;
- the operator did not exclude extra updaters;
- the device's latest telemetry shows an updater that is enabled.

An operator cannot send the stamp. The server removes every capitalization of it from every command. Every other command keeps today's bounds: 30 minutes of apt, a 35-minute backstop, 31 minutes 30 seconds at the agent and a 40-minute deadline. If an enabled DietPi update is pending but the server did not stamp the command, the result says `skipped (insufficient_time)`. DietPi is not started. The command stays `success` when apt succeeded, and the badge shows an action item (see [Results and truthful outcomes](#results-and-truthful-outcomes)).

**Choose a patch window of at least 90 minutes.** A run on an opted-in host can last up to 88 minutes at the agent, and the host stays reserved for up to about 87 minutes. A shorter window can end while DietPi is still running. The window and its times are in UTC (see [Time display](../../README.md#time-display)).

**Avoid DietPi's `cron.daily` time, 06:25 by default.** DietPi checks for updates from `/etc/cron.daily/dietpi`. The worker waits while that job runs, but a check that starts after the worker's last poll is not seen. See [Residual risks](#residual-risks). `cron.daily` runs in the host's local time zone, and the patch window is in UTC. Convert before you compare them.

### Reboots and the extra-updater step

The step never starts a reboot, and the DietPi step cannot start one. A reboot goes only through the existing reboot gate (see [Manual patch and reboot](../../README.md#manual-patch-and-reboot)).

- After the step, the worker records whether a reboot is required. On DietPi a reboot is required when `/run/reboot-required` exists, or when `/lib/modules/<running kernel>` does not exist.
- If the host reboots during the step, the outcome is `interrupted`.
- A manual run reboots only when the operator ticked **Reboot automatically if the patch requires it**, `commands.allow_reboot` is `true` and a reboot is required after the run.
- A scheduled run treats "DietPi succeeded and a reboot is now required" as a reboot-class change. It adds the entry `dietpi` to the applied reboot-class list only when all four hold: the run released reboot-class holds, the run succeeded, DietPi succeeded and a reboot is required after it. The usual rules then apply: `commands.allow_reboot`, the dpkg lock wait and one reboot per command.
- A DietPi step that started and did not succeed makes the command `failed`, so "reboot if required" does not reboot. A step that was refused before it started does not make the command fail, so the reboot rules apply to the apt part as usual.

### The meaning of unknown

rIOt never reports DietPi as up to date unless it has proof that DietPi's own check finished since boot and found nothing. DietPi leaves no such proof, so a quiet host reports **unknown**, not "up to date". Unknown never raises a "Needs you" item. The dashboard says why:

| Reason | Meaning | Fix |
|---|---|---|
| `check_disabled` | `CONFIG_CHECK_DIETPI_UPDATES` in `/boot/dietpi.txt` is not exactly `1` | Set `CONFIG_CHECK_DIETPI_UPDATES=1` |
| `not_checked_since_boot` | The check is on, but DietPi has not found an update since boot | None. This is the normal quiet state |
| `config_unreadable` | `/boot/dietpi.txt` could not be read | Check the file's permissions |
| `version_unreadable` | `/boot/dietpi/.version` is missing a version field or has a non-numeric one | Check the file. Do not edit it by hand |
| `detection_failed` | Detection hit its 1-second limit or a read error | None. The next collection retries |

An update is "waiting" only when DietPi's own flag file `/run/dietpi/.update_available` names a newer version, or `/run/dietpi/.live_patches` exists. DietPi writes the flag from its own update check, which runs from its daily cron job and its post-boot job. rIOt reports `check_disabled` when `CONFIG_CHECK_DIETPI_UPDATES` is not `1`.

rIOt reads these files as data. It never runs DietPi to detect an update.

#### Which flags rIOt believes

`/run/dietpi` is world-writable on stock DietPi, so any local user can create a file there. The agent and the worker therefore believe a flag only when root wrote it. A flag counts only when all of these hold, checked on the file that is actually read:

- it is a regular file, and not a symlink;
- it is owned by root (uid 0);
- no group or other user can write to it;
- it has exactly one link.

A flag that fails any check counts as absent. It is not an error and never produces `detection_failed`. A forged flag therefore cannot make a host look like it has a pending update, and cannot start auto-patch. DietPi, running as root with umask 0022, writes its flags as root-owned 0644 files, so a real flag passes.

A containerised agent that reads the host through a mount of `/` and runs in a user namespace with a uid mapping is **not supported** for DietPi detection (DP-SEC-006). With such a mapping, the uid that the container sees as 0 may not be host root, so the owner check cannot prove that root wrote the flag. Where host root is not mapped into the container, it appears as the overflow uid, so no flag is believed and the host reads `unknown`. Run the agent on the host for DietPi detection.

### What DietPi does during a run

rIOt does not change DietPi's behavior. `dietpi-update` does these things by itself:

- It stops and restarts the services it manages. This includes software installed through `dietpi-software`, such as CUPS or VPN servers. They are down until the step ends, up to the 40 minutes limit.
- It runs `apt-get autopurge`. This removes packages that apt considers no longer needed, which can include a package you installed by hand and that apt marked as automatic.
- It sends a survey upload only if the host has opted in to DietPi's survey.
- A major upgrade (for example DietPi 9 to 10) can change the kernel or firmware and needs a reboot.

The dashboard's Patch dialog discloses the first two points.

**The `CONFIG_CHECK_APT_UPDATES=2` caveat.** With `CONFIG_CHECK_APT_UPDATES=2` in `/boot/dietpi.txt`, DietPi upgrades apt packages by itself, outside rIOt's control. rIOt reports a notice and does nothing about it. That upgrade runs apt, so it can take the dpkg lock during a run. A run that meets the lock fails at once, and the result says so.

### Results and truthful outcomes

The result names each updater's outcome, and a first line that states both parts, for example `apt: succeeded; dietpi: failed (exit 1)`.

| Outcome | Meaning |
|---|---|
| `success` | DietPi exited 0 |
| `failed` | DietPi exited non-zero, or the step could not start (for example launcher setup failed). The result carries the exit status and the last lines of output |
| `timed_out` | The 40-minute limit expired. The whole process tree was terminated. DietPi's state is uncertain: services may be stopped. Check `/var/lib/dietpi/logs/dietpi-update.log` |
| `interrupted` | The service stopped or the host rebooted during the step. State is uncertain. The worker never runs the step again |
| `skipped` | DietPi was not started. The reason says why (see below) |

The command is `failed` only when one of these is true:

- the apt part did not succeed;
- an updater **started** and did not succeed (`failed`, `timed_out` or `interrupted`).

An updater that was skipped before it started leaves a successful apt run `success`, whatever the reason. Nothing on the host changed, so the command is not red. This replaces the EXTRA-UPD-001 rule that made any refusal fail the whole command (DIETPI-PATH-001). A launcher problem that is reported as `failed` (`launcher setup failed: ...`) is not a skip, so it still fails the command. Apt's own results (version changes and hold restoration) are reported unchanged.

A post-run refresh note can add lines to the apt result line, so the updater detail lines do not always start at line 3 (see [Runs with extra updaters](#runs-with-extra-updaters)).

A refusal is not hidden. The first line of the result still names it, for example `apt: succeeded; dietpi: skipped (unsafe_dietpi_path)`, and the detail line stays. A refusal is any skip except the neutral ones: `not_enabled`, `status_unknown`, `nothing_pending`, `excluded_by_operator` and `apt_not_successful`. For a refusal, rIOt also does two things:

- The agent sends one warning event, `DietPi update skipped on <host>: <reason in words> (command <id>, origin <origin>)`. It sends at most one per command and updater, across agent restarts. A neutral skip sends none. The server composes the message from its own table of reasons. If an event carries a reason the server does not know, it keeps the event with generic text and drops the reason.
- The patch badge reports the refusal. See [The patch badge on DietPi hosts](#the-patch-badge-on-dietpi-hosts).

**Results from an older worker.** A worker older than this change recorded a refused updater as an `error`, so the dashboard showed a red failed command even though apt had succeeded. That history stays as it was. The server recognises such a run when the first line is `apt: succeeded; ...`, every other part of it is a refusal, and the result has no other failure signal. It then shows the Blocked badge, not "the last patch run failed". Any other failure signal keeps the red item: an apt failure, a hold restoration error, a version verification error, an interrupted part, a timeout, or an extra line in the result.

DietPi's output is captured in its own labelled section. The section is capped at 128 KiB inside the existing 256 KiB cap for the whole run. When output is cut, the end is kept and the cut is marked. The section always ends with DietPi's own log path, `/var/lib/dietpi/logs/dietpi-update.log`.

The result also records the update source that was used, whether a reboot is required after the step, and the version before and after.

### Refusal reasons

Each reason below means the step did not start, so DietPi changed nothing on the host. The reason appears as `skipped (<reason>)` in the result. A skip never fails a successful apt run (see [Results and truthful outcomes](#results-and-truthful-outcomes)). The badge class of each refusal is in [The patch badge on DietPi hosts](#the-patch-badge-on-dietpi-hosts).

| Reason | Meaning | Fix |
|---|---|---|
| `apt_not_successful` | The apt part, including hold restoration, did not succeed. DietPi is never started after an apt failure | Fix the apt failure that the result describes, then run Patch again |
| `not_enabled` | The agent did not ask for DietPi, or the root policy file does not list it. A note `root policy not usable: ...` means the policy file failed its safety checks | Opt in on both sides. Re-run `install.sh` as root. Neutral: the command does not fail |
| `status_unknown` | A fresh read of DietPi's state at the start of the step said unknown (see [The meaning of unknown](#the-meaning-of-unknown)) | Fix the reason named in the note. Neutral |
| `nothing_pending` | DietPi had no update at the start of the step | None. Neutral |
| `insufficient_time` | One of these: the service's effective backstop is below 83 minutes 30 seconds, or the worker cannot read it; fewer than 47 minutes 30 seconds of the 80-minute budget remain; or the server did not stamp the extended budget | Re-run `install.sh` as root so the drop-in is in force. Check with `riot-agent doctor`. If apt took very long, run Patch again later. Make sure `commands.allow_patching` is true |
| `non_default_update_source` | The resolved `DEV_GITOWNER` in `/boot/dietpi.txt` is not `MichaIng`, or the file could not be read | Remove or empty `DEV_GITOWNER` in `/boot/dietpi.txt`. See [Update source rule](#update-source-rule) |
| `unsafe_dietpi_path` | A path that root executes or reads failed the root trust walk: DietPi's code or settings under `/boot`, a parent directory, or the three entries of `/var/tmp/dietpi` that root interprets. The note names the first problem. On a stock DietPi host the walk passes, so this reason is a **possible tampering signal**: something that should be root-only is not. It does not clear by retrying | Investigate the named path as root: check its owner and mode, and find out who changed it. Restore root ownership and remove group and other write permission. rIOt does not run DietPi until the path is root-only. See [The root trust rule](#the-root-trust-rule-and-vartmpdietpi). A note that starts with `/run/dietpi` comes from a worker older than this fix: re-run `install.sh` as root (see [Upgrading a host that was refused for `/run/dietpi`](#upgrading-a-host-that-was-refused-for-rundietpi)) |
| `min_interval` | DietPi was started less than 60 minutes ago, or the start history could not be read | Wait, then run Patch again. If the note says the history cannot be read, review `/var/lib/riot-maintenance/` as root |
| `tmp_not_private` | The launcher could not give the step its own empty `/tmp` (see [How the step is isolated](#how-the-step-is-isolated)). `/tmp` is not its own mount point, is not tmpfs, or is not empty | DietPi normally mounts `/tmp` as tmpfs from `/etc/fstab`. Restore that default and reboot |
| `rundir_not_private` | The launcher could not give the step its own empty `/run/dietpi` (see [How the step is isolated](#how-the-step-is-isolated)). It stopped before DietPi started. Causes: `/run` is not its own mount point; making `/run` private failed; mounting the tmpfs failed; the proof of the new tmpfs failed; `/run/dietpi` exists but is a symlink, is not a directory or is not owned by root; or the check of `/run/dietpi` failed with an error other than "does not exist" | The host's mount layout prevented the isolation, and a retry does not change that. On DietPi `/run` is a tmpfs from systemd, so a layout where it is not its own mount is unusual. Run `findmnt /run` and `ls -ld /run/dietpi` on the host, restore the default layout, and make sure `/run/dietpi` is a plain directory owned by root. Then run Patch again. Doctor does not check this yet (see [Known limits](#known-limits)) |
| `mount_propagation_unverified` | The launcher could not prove that `/`, `/boot` (and `/boot/firmware`, when mounted) are shared with the host's mounts. Or the service itself has `PrivateTmp` or `MountFlags` set. Or, after the `/run/dietpi` setup, the same check failed again | Run `systemctl show riot-maintenance.service -p PrivateTmp -p MountFlags`. It must print `PrivateTmp=no` and an empty `MountFlags=`. Remove any drop-in that sandboxes the unit, then re-run `install.sh` as root |
| `dietpi_busy` | Another DietPi program ran for the whole 5-minute wait. This covers any `/boot/dietpi/` program except the cloudshell, and the daily `cron.daily` job | Wait for the other run to end, and keep the patch window clear of 06:25. Then run Patch again |
| `dpkg_locked` | Another apt or dpkg process held the dpkg lock for the whole 5-minute wait, or the lock state could not be read | Wait for the other package work to end, then run Patch again |
| `excluded_by_operator` | The operator unticked **Apply DietPi update in this run**. Written by the agent. Neutral | None |

A launcher problem other than the three isolation reasons above (`tmp_not_private`, `rundir_not_private`, `mount_propagation_unverified`) is reported as `failed` with `launcher setup failed: ...`. DietPi was not started in that case either, but the command fails, because the result is `failed`, not `skipped`.

### Update source rule

DietPi can update from a different GitHub owner or branch. rIOt only runs DietPi when the update source owner is exactly `MichaIng`.

- The worker resolves the source with DietPi's own rule: the first `DEV_GITOWNER` line in `/boot/dietpi.txt` wins, and an empty value means `MichaIng`. A carriage return or trailing space in the value fails the check.
- A `DEV_GITOWNER` of any other value is refused with `non_default_update_source`. The agent reports readiness `non_default_update_source`, and the badge shows an action item.
- The worker checks the owner only. A different `DEV_GITBRANCH` does not block the step, but the dashboard shows a notice, and the result records the owner and branch it used.
- To fix a refusal, remove `DEV_GITOWNER` from `/boot/dietpi.txt` or set it to `MichaIng`.

This rule exists because the step runs DietPi as root. A compromised agent cannot point DietPi at another repository.

### The root trust rule and /var/tmp/dietpi

Before it runs DietPi, the worker checks as root the files that root executes or reads. It refuses with `unsafe_dietpi_path` when a non-root user could change any of them. DietPi runs as root, so a file that another user controls would run as root.

The check has three parts.

**Parents.** `/`, `/boot`, `/run`, `/var` and `/var/tmp` must be root-owned. A parent that is group- or world-writable fails unless it has the sticky bit. `/run` itself stays a checked parent.

**Trees.** These are walked entry by entry, to a depth of 4 and 4096 entries:

- `/boot/dietpi`, the code that DietPi executes;
- `/boot/dietpi.txt`, the settings that DietPi reads.

Every entry must be owned by root, with no group or world write permission. Symlinks are allowed only when root owns them. A limit that is reached counts as a failure. A FAT `/boot` that is mounted with permissive file modes (for example world-writable) fails the walk, because FAT has no owners.

**Exact paths.** Only these three entries under `/var/tmp/dietpi` are checked, each by one `lstat`. Nothing below them is walked:

- `/var/tmp/dietpi`, a directory;
- `/var/tmp/dietpi/logs`, a directory, when it exists;
- `/var/tmp/dietpi/dietpi-update_reinstalls`, a regular file, when it exists.

Each must be owned by root, must not be a symlink and must not be group- or world-writable. A sticky bit does not excuse a writable mode here: root-owned `0777` and `1777` both fail. The file must also have exactly one link.

**What is not checked, and why.**

- `/run/dietpi` is not checked. Stock DietPi creates it at every boot as `0777`, root-owned and without the sticky bit, so the old check refused every DietPi host. `dietpi-update` never reads it. It only writes and removes flag files there. The launcher gives the step a private empty one instead (see [How the step is isolated](#how-the-step-is-isolated)).
- The contents of `/var/tmp/dietpi/logs` are not checked. With DietPi-RAMlog, the default, `logs/dietpi-ramlog_store` mirrors `/var/log` with its original owners and modes. That includes `0664` files and service-owned directories, so a tree walk could never pass on DietPi 9. Root copies those entries as data (DietPi's Patch_10_4 uses `cp -a`, which does not follow links and keeps the owner), and never runs them. The only file root acts on is `dietpi-update_reinstalls`, and it is checked.
- During a DietPi 9 run, root also writes into `logs/` (the update log, the apt log and a backup database), and follows symlinks when it does. That is safe because `logs` and `/var/tmp/dietpi` are proved root-only and cannot be replaced by a non-root user.

**Reading an `unsafe_dietpi_path` refusal.** On a stock DietPi host the check passes. A refusal therefore means that DietPi's code or settings, or one of the three exact paths, is not root-only. Treat it as a possible tampering signal. The badge shows **Needs you** with an action to investigate the named path. rIOt will not run DietPi until the path is root-only, and retrying does not change that.

DietPi 10.4 and later migrate `/var/tmp/dietpi` to `/var/lib/dietpi`. That migration runs as root during the update, and it reads from `/var/tmp/dietpi`. While the installed DietPi is older than 10.4, the directory must therefore exist and pass the walk. Otherwise the step is refused.

**Never copy, move or sync anything out of `/var/tmp/dietpi` by hand.** `/var/tmp` is writable by every user. A root copy of content that a non-root user created can bring symlinks and foreign ownership into `/var/lib/dietpi`, where DietPi later writes as root. DietPi's own migration handles this directory, and the root trust walk guards it. If the walk refuses a host, find out why a non-root user owns or can write the path, and fix the ownership and permissions as root. If the directory is missing on a DietPi older than 10.4, update DietPi once by hand with its own tools. After 10.4 the directory is not required.

### How the step is isolated

DietPi's working directory is `/tmp/DietPi-Update`. If a non-root user owned that directory when DietPi started, the user could replace files that DietPi then runs as root. To prevent this, the worker starts DietPi through its own launcher, `riot-maintenance --run-extra dietpi`. The launcher:

1. creates a private mount namespace for the step only;
2. makes only `/tmp` private and read-only in that namespace, then mounts a fresh empty tmpfs on it;
3. proves, before DietPi starts, that the new `/tmp` is a different, empty, root-owned tmpfs that the host cannot see;
4. then starts the fixed `dietpi-update 1`.

The tmpfs, and DietPi's working directory in it, disappear when the last step process ends. No stale `/tmp/DietPi-Update` survives a killed run.

#### A private /run/dietpi

Stock DietPi makes `/run/dietpi` world-writable (`0777`) without the sticky bit. During `dietpi-update 1`, root writes flag files there and removes others, and each of those operations follows a symlink. A local user without root rights could plant a symlink there and make root truncate or overwrite an arbitrary file with a version string or a package count. The kernel protection against this (`fs.protected_symlinks`) does not apply to a directory without the sticky bit. To close this for the runs that rIOt starts, the launcher gives the step its own `/run/dietpi`. When `/run/dietpi` exists, the launcher:

1. proves, without following links, that `/run/dietpi` is a directory owned by root;
2. checks that `/run` is a mount point of its own;
3. makes `/run` and what is mounted below it private in the step's namespace only;
4. mounts a fresh tmpfs on `/run/dietpi` with mode `0755`, `nosuid`, `nodev` and `noexec`, limited to 1 MiB and 64 inodes;
5. proves that the new `/run/dietpi` is a tmpfs, owned by root, mode `0755`, empty, not the host's directory and not shared with the host;
6. checks again that `/`, `/boot` and `/boot/firmware` still propagate to the host, and only then starts DietPi.

Any failure stops the step before DietPi starts, with `skipped (rundir_not_private)`. A failed re-check in step 6 is reported as `mount_propagation_unverified`. When the host has no `/run/dietpi`, the launcher creates and mounts nothing, and DietPi creates the directory itself as root.

**What DietPi sees.** An empty `/run/dietpi`. Everything it writes there, and every removal it makes, dies with the step. DietPi never reads these files during `dietpi-update 1`, so this changes nothing about what the update does. The rest of `/run` is the host's own: the systemd sockets and `/run/lock` are the same mounts, so `dietpi-services` and systemd work as before. The host's `/run/dietpi` is not touched by the step.

**Side effect.** Mounts and unmounts that happen under `/run` on the host while the step runs do not reach the step. For example, the `/run/user/<uid>` directory of a user who logs out stays in place until the step ends. The 85-minute service backstop bounds this. It is the same kind of effect as the private `/tmp`.

#### Flag cleanup after a successful step

Because the step's own writes land in the private directory, its removal of DietPi's two flags also dies with the step. DietPi removes `.update_available` and `.live_patches` itself after a successful update. To keep the host's flags truthful, the worker does the same on the host after a step with outcome `success`:

- It removes `/run/dietpi/.update_available` and `/run/dietpi/.live_patches`. It removes nothing else: `.apt_updates` and `.dietpi_motd` stay.
- It opens `/run/dietpi` without following a symlink and requires the directory to be owned by root. If it is not, nothing is removed and the updater result carries the note `/run/dietpi not root-owned; flags left`.
- It removes each name through that directory handle. A symlink with a flag's name is removed itself, and its target is never touched. A missing file is not an error.
- It never creates or writes anything there.
- It runs after a `success` only, never after `failed`, `timed_out`, `interrupted` or a skip.
- It runs before the worker reads DietPi's state again after the step. A stale `.live_patches` would otherwise read as a pending update and trigger auto-patch again.
- Any other problem becomes a note of at most 200 bytes on the updater result, such as `flag cleanup failed: ...`. A note never changes the outcome, which stays `success`.

**DietPi's own mounts take effect normally.** The launcher keeps every mount except `/tmp` shared with the host, and proves it against the host's mount table. Anything DietPi mounts or unmounts, and every edit of `/etc/fstab`, behaves as if DietPi ran unconfined as root. The service unit itself carries no `PrivateTmp`, `MountFlags` or `Protect*` settings. The worker refuses a unit that does (`mount_propagation_unverified`).

This matters for the DietPi 9 to 10 update on a Raspberry Pi. That update (DietPi's `rpi_firmware_migration`) moves the FAT boot partition from `/boot` to `/boot/firmware`, rewrites `/etc/fstab` and remounts. DietPi's files in `/boot/dietpi` then live on the root file system. The change is visible to the host at once, so rIOt's detection keeps working. The host still needs a reboot afterwards. See [Reboots](#reboots-and-the-extra-updater-step).

### Residual risks

- **The `cron.daily` race.** Because DietPi's own guard cannot see a run in the host's `/tmp`, the worker scans for other DietPi programs before it starts and waits up to 5 minutes. A DietPi run that starts after the last poll is not seen. In practice this is the daily `cron.daily` check at 06:25, or an administrator's manual run. The overlap lasts at most the 40-minute step. A check-only run can rewrite the flag file. With `CONFIG_CHECK_APT_UPDATES` set to 1 or 2 it can also run apt. The run that meets the apt lock second fails at once, and the result says so. Keep the patch window away from 06:25.
- **DietPi's own exposure, which exists without rIOt.** DietPi's `cron.daily` job and its post-boot job run `dietpi-update 2` as root in the host's shared `/tmp`, with the same working directory. A local user who can win a race there could attack those runs. rIOt's step avoids this exposure, but it cannot remove it from DietPi's own jobs. Consider reporting this to DietPi upstream at <https://github.com/MichaIng/DietPi/issues>.
- **DietPi's own exposure in `/run/dietpi`, which also exists without rIOt.** DietPi's `cron.daily` job runs `dietpi-update 2` as root every day. It writes `.update_available` into the world-writable, non-sticky `/run/dietpi`, and the write follows a symlink. A local user who plants a symlink there can make that root run truncate or overwrite a file with a version string. rIOt's private `/run/dietpi` protects only the runs that rIOt starts. It cannot protect DietPi's own jobs. The next section lists host settings that reduce this exposure.
- **A remount of `/tmp` inside the step.** A `mount -o remount /tmp` by DietPi would act on the step's private tmpfs. `dietpi-update` does not do this today.

### Host hardening for DietPi hosts (recommended)

These are recommendations for the DietPi hosts you run, PiVPN and PiCUPS. rIOt does not apply them: it does not change DietPi-owned system state outside the step, and DietPi's tmpfiles rule recreates `/run/dietpi` at every boot. Each one is optional. The realistic attacker is a compromised network-facing service account on the host, such as the account that runs CUPS.

1. **Make `/run/dietpi` sticky.** DietPi creates the directory at every boot with the line `d /run/dietpi 0777` in its tmpfiles file, which is `dietpi.conf` in `/etc/tmpfiles.d`. Do not edit that file: a DietPi update can overwrite it. Add a local override instead. `systemd-tmpfiles` reads the files in name order, uses the first line for a path and ignores later lines for the same path. The override must therefore have a name that sorts before `dietpi.conf`, for example `/etc/tmpfiles.d/00-dietpi-run.conf`, with this content:

   ```
   d /run/dietpi 1777 root root -
   ```

   Check the result with `systemd-tmpfiles --cat-config`: the `1777` line must come before DietPi's line. The reverse order keeps `0777`, because the later line is ignored with a `Duplicate line for path` message. With the sticky bit, a user cannot replace or remove another user's file in the directory, and `fs.protected_symlinks` then applies to root's writes. Test on one host first: DietPi's own scripts must still write their flag files there after a reboot.

2. **Turn on the kernel's link and file protections.** On PiCUPS, `fs.protected_symlinks` and `fs.protected_regular` were `0` when the DIETPI-PATH-001 security review looked. Read the current values on each host first with `sysctl fs.protected_symlinks fs.protected_hardlinks fs.protected_regular`. Then create `/etc/sysctl.d/99-riot-protected.conf` with:

   ```
   fs.protected_symlinks = 1
   fs.protected_hardlinks = 1
   fs.protected_regular = 2
   ```

   Apply it with `sudo sysctl --system`. These settings protect every sticky temporary directory on the host, `/tmp` and `/var/tmp` included, not only `/run/dietpi`. They do not protect a non-sticky directory, which is why item 1 comes first.

3. **Report it upstream.** Tell the DietPi project that `/run/dietpi` is created world-writable without the sticky bit, and that root writes follow symlinks there. Open an issue at <https://github.com/MichaIng/DietPi/issues> and ask for `1777` in the tmpfiles rule, or for a root-only directory.

Check each step on one host first. A wrong tmpfiles file or sysctl value takes effect at the next boot or the next `sysctl --system`, and rIOt does not monitor it.

### Upgrading a host that was refused for /run/dietpi

A worker older than this fix refuses every stock DietPi host with `unsafe_dietpi_path` and a note that starts with `/run/dietpi `, because DietPi makes that directory `0777`. This is a false positive. The fix is in the worker, and a worker reaches a host only through a root run of `install.sh`:

1. Update the rIOt server first. The server alone changes the badge of such a host from **Needs you** to **Blocked** and removes its "last patch run failed" item, with the text `DietPi update blocked: /run/dietpi permissions (fixed by this rIOt release; re-run install.sh as root on this host to apply the fix)`. It changes nothing on the host.
2. On the host, re-run `install.sh` as root with the matching `--version` (without `v`) and your existing server URL, and without `--bootstrap-key`. The re-run installs the new worker and agent together. Never copy the worker binary alone: a new worker with an old agent is not a supported pairing.
3. Run doctor, then one manual Patch.

The **Blocked** badge does not clear when the installer finishes. The badge reads the latest finished OS patch run, so it stays until the next OS patch run ends after the fix is installed. The manual Patch in step 3 clears it. The per-host steps for the fleet are in the [README](../../README.md#fix-for-stock-dietpi-hosts-dietpi-path-001).

### Downgrading below this release

Archive `/var/lib/riot-maintenance/current.json` as root before you downgrade the worker or the agent below this release. The new release records a `success` result that carries a refused updater. A worker or agent from before this release treats that combination as invalid and can reject the stored history. Do not delete the file; copy it somewhere safe. Downgrades are otherwise not supported.

### Known limits

- **A backward clock jump disables the 60-minute interval while it lasts.** The worker measures the 60 minutes from the start times it recorded in its root-owned history. It ignores a record dated in the future. If the host clock jumps backward (for example a Pi without a hardware clock that boots with a stale time before NTP corrects it), the newest recorded start can lie in the future. The worker then skips the interval check for as long as the clock stays behind that time, not only once. The other gates still apply: an update must be pending from the `MichaIng` source, the trust walk, the busy and lock checks, and the time budget. A compromised agent cannot move the clock. The fix is tracked as a follow-up.
- **Event de-duplication works for a single server process only.** The server stores one "DietPi update started" and one "finished" event per command. It drops repeats with an in-memory lock around a database check, not with a database constraint. With one rIOt server process, which is today's deployment, this is exact. Two server replicas on one database could store a duplicate event. The check also keys on the command and the event type, not on the updater, so a second updater will need the key extended.
- **DietPi's own daily job still writes into a world-writable `/run/dietpi`.** `cron.daily` runs `dietpi-update 2` as root, outside rIOt's step. That exposure is upstream's. See [Residual risks](#residual-risks) and [Host hardening for DietPi hosts](#host-hardening-for-dietpi-hosts-recommended).
- **The Blocked badge stays until the next OS patch run ends after the fix is installed.** The badge reads the latest finished OS patch run. Re-running `install.sh` does not change that run's stored result, so a host that was refused before the fix keeps its Blocked badge until a run finishes with the new worker. Run one manual Patch after the re-run.
- **Doctor has no isolation probe yet.** For `tmp_not_private`, `rundir_not_private` and `mount_propagation_unverified`, the badge action says to run `riot-agent doctor`. Doctor checks that DietPi is present, the root-side opt-in, the helper, and the service backstop and sandbox settings. It does not check that `/tmp` or `/run` is its own mount, or the mount propagation. Doctor can therefore be green on a host that the launcher refuses. Look at the mounts yourself with `findmnt /tmp`, `findmnt /run` and `ls -ld /run/dietpi`. A doctor check for the isolation preconditions is a recorded follow-up (DIETPI-PATH-001 QA note 1).
- **Real Raspberry Pi hardware has not been tested.** The first DietPi 9 to 10 update on PiVPN or PiCUPS is the first time the launcher meets `rpi_firmware_migration` on a real kernel. Run `riot-agent doctor` and one manual Patch before you rely on the schedule.

### Check with doctor

With `commands.allow_extra_updaters` set, run doctor as the service account:

```bash
sudo -u riot /usr/local/bin/riot-agent -config /etc/riot/agent.yaml doctor
```

The **Extra Updaters** section prints one pass or fail line for each check, with the fix on each failure. It reads only. It never runs DietPi.

| Check | Passing line |
|---|---|
| DietPi is present | `dietpi detected (<version>)` |
| The root side lists it | `dietpi: the root-side opt-in lists it (/etc/riot-maintenance/extra-updaters.json)` |
| The helper supports it | `dietpi: the maintenance helper can run it (request version 2)` |
| The service allows it | `dietpi: the maintenance service allows 1h25m0s with no mount sandbox` |
| The source is trusted | no line. A failure prints `its update source is not the trusted default` |

On a host without DietPi, doctor says `dietpi: not applicable here`. Doctor prints a warning when `commands.allow_patching` is false.

### The patch badge on DietPi hosts

EXTRA-UPD-001 also changed when the badge says **Needs you**. A host shows **Needs you** only when work is waiting and nothing will apply it:

- updates are pending (apt or DietPi), or a reboot is required now, and
- nothing will apply them, for example auto-patch is off, or DietPi is pending but not enabled.

A setting by itself, such as "auto-patch off" on a host with nothing pending, is shown as neutral information, under **Information** in the badge text. The badge reads **Manual** when nothing needs you and nothing patches the host automatically. **Manual** is grey and does not count toward "N hosts need you". The full rules are in the [README](../../README.md#patch-badge).

#### Refused updaters: Blocked and Needs you

DIETPI-PATH-001 adds a fourth badge, **Blocked** (amber). The badge looks at the latest finished OS patch run. It reports a refusal when that run was `success` and refused an updater, that updater is still pending and enabled, and the first line of the result names the refusal. A neutral skip raises nothing. If the updater is no longer pending, the refusal becomes one line under **Information**: `The last patch run skipped DietPi: <reason in words>.`

The reason decides the class:

| Refusal | Badge | Text and action |
|---|---|---|
| `tmp_not_private`, `mount_propagation_unverified`, `rundir_not_private` | Blocked | `DietPi update blocked: <reason in words>; this host's mount layout prevented rIOt from isolating the step`. Action: `Run riot-agent doctor on this host.` The text never says that a retry fixes it, because the cause is the host's mount layout |
| `dietpi_busy`, `min_interval`, `dpkg_locked` | Blocked | `DietPi update blocked: <reason in words>`. Action: `Nothing to do; rIOt retries on the next patch run.` These conditions are temporary |
| `unsafe_dietpi_path` with a note that starts with `/run/dietpi ` | Blocked | The false positive of a worker older than this fix: `DietPi update blocked: /run/dietpi permissions (fixed by this rIOt release; re-run install.sh as root on this host to apply the fix)`. Action: `Re-run install.sh as root on this host to apply the fix.` |
| `unsafe_dietpi_path`, any other path | Needs you | `DietPi update blocked: <path> permissions`. Action: `Investigate the named path on this host (owner and permissions); rIOt will not run DietPi until it is root-only.` This is a possible tampering signal and never clears by retrying |
| `non_default_update_source` | Needs you | Action: `Set DEV_GITOWNER back to MichaIng in /boot/dietpi.txt.` |
| `insufficient_time` | Needs you | Action: `Lengthen this host's patch window to at least 90 minutes.` |

Each text also carries the bounded detail from the run, up to 160 bytes, with control characters removed.

**Precedence.** Any action item makes the badge **Needs you**. If there is no action item and at least one Blocked item, the badge is **Blocked**. Otherwise the badge is **Auto**, **Manual** or its other values, as before. When a host has both, **Needs you** wins and the Blocked reasons are still listed.

**Counting.** The **N hosts need you** button counts **Needs you** hosts only. A **Blocked** host has its own **N blocked** button and filter beside it. The two filters exclude each other. The badge tooltip lists blocked items under **Blocked**, with the line `rIOt did not start these updates. This is not a failure of the patch run.`

**Old worker results.** A run from a worker older than this change is `failed`, but the server reads it the same way when the refusal is the only cause (see [Results and truthful outcomes](#results-and-truthful-outcomes)). The server update alone therefore turns such a host's red badge into **Blocked** or **Needs you**, and removes its "last patch run failed" item, without a new patch run.

**API.** `GET /api/v1/fleet/patch-status` returns `patch_badge.kind: "blocked"` and `patch_badge.explanation.blocked`, a list of items in the same shape as `needs_you`. The list is always present and can be empty. A client that matches `kind` exactly must accept `blocked`.

## Repair through the existing API

Send this JSON through your existing authenticated administrator API client to `POST /api/v1/devices/{device-id}/commands`:

```json
{"action":"os_update","params":{"mode":"repair"}}
```

This adds no endpoint or Repair UI button. Cookie-authenticated API writes still need the normal same-origin/Origin and JSON content-type requirements. The agent's `commands.allow_patching` must be enabled. Do not write the worker inbox or start the service manually as a substitute for authenticated dispatch.

Wrong mode types and unknown mode values are refused. The server removes every client-supplied `include_reboot_class`. Two paths can release reboot-class holds: the scheduled patch policy, and a manual `full` or `security` run whose request carries `reboot_if_required: true` (PATCH-FLOW-001). The server validates that parameter against the device's latest telemetry and then sets `include_reboot_class` itself. The server rejects `reboot_if_required: true` together with `mode: repair`. Repair always preserves those holds and never requests reboot.

## Installed privilege boundary

| Path | Owner and purpose |
|---|---|
| `/usr/local/lib/riot/riot-maintenance` | root:root 0755, signed fixed worker. With no arguments it runs the worker. It accepts only two other forms: `--capabilities` (read-only probe) and `--run-extra dietpi` (the DietPi launcher, started only by the worker itself). Any other argument is an error |
| `/etc/riot-maintenance/extra-updaters.json` | root:root 0644, written only by `install.sh`. Lists the extra updaters the root side allows. Absent on hosts that never opted in |
| `/etc/riot-maintenance/run-limit.json` | root:root 0644, created by `install.sh` only when missing, with `{"version":1,"max_runs_per_hour":12}`. Only root edits it. Read by the helper at each start and by `doctor`. See [History rotation, run limit and hold time](#history-rotation-run-limit-and-hold-time-patch-dash-001) |
| `/etc/systemd/system/riot-maintenance.service.d/50-riot-extra-updaters.conf` | root:root 0644, written only by `install.sh`. Sets `RuntimeMaxSec` to 85 minutes (opted in) or 35 minutes (revoked) |
| `/usr/local/lib/riot/riot-agent-apply` | root:root 0755, signed agent installer with shared exclusion protocol |
| `/etc/systemd/system/riot-maintenance.service` | root:root 0644, fixed independent service |
| `/var/lib/riot/maintenance-request.json` | Agent-written bounded input; never a root output destination |
| `/var/lib/riot-maintenance/` | root:riot 0750; root-owned results readable by the agent, files 0640 |
| `/run/lock/riot-maintenance.lock` | root:root 0600, shared nonblocking flock; never unlink or replace it to bypass contention |

The worker request is capped at 4096 bytes and accepts exactly protocol version, canonical command UUID, closed mode and reboot-class boolean. A request that includes an extra updater carries version 2 and one more field, a list of updater identifiers. It never carries a command, argument, environment value or path. Missing/duplicate/unknown/null/trailing/malformed fields fail. Safe file access rejects symlinks, unsafe owners/modes/parents, nonregular files and oversized data. Root publishes only beneath its validated state directory.

The extra-updater step adds no sudoers line. The privileged path is the root worker, a root-owned policy file and a unit drop-in.

The only new service grant is the exact `systemctl start --no-block riot-maintenance.service`, invoked with `sudo -n`. It grants no arbitrary unit, shell, property, helper argument or environment. Direct apt/dpkg upgrade grants are removed from the managed apt policy. Retained hold/unhold grants use these complete argument expressions with sudo 1.9.10+:

```sudoers
riot ALL=(root) NOPASSWD: /usr/bin/apt-mark ^hold [a-z0-9][a-z0-9+._:-]*( [a-z0-9][a-z0-9+._:-]*)*$
riot ALL=(root) NOPASSWD: /usr/bin/apt-mark ^unhold [a-z0-9][a-z0-9+._:-]*( [a-z0-9][a-z0-9+._:-]*)*$
```

Use the installer to publish and validate policy rather than appending these rules beside old wildcard grants. Each operand starts with a lowercase alphanumeric; options, paths, equals, shell syntax and control-character separators cannot match. Agent-side package validation alone cannot constrain a compromised agent invoking sudo directly. Broader grants elsewhere in effective policy must also be reviewed; the installer preserves unrelated administrator policies.

The service uses root, `Type=exec`, `Restart=no`, journal output and `KillMode=control-group`, with no dependency tying its lifetime to `riot-agent.service`. It does not inherit the agent memory cap. It is started on an explicit request, not enabled as a boot-time package job.

## Holds, restart recovery and update coordination

The worker snapshots existing managed holds, releases only tracked/installed/held/classified packages for authorized updates, restores holds after success/failure/interruption and records version changes. Operator holds stay intact. Corrupt or unsafe metadata releases nothing. Restoration failure prevents a clean-success result. Agent hold reconciliation pauses behind a barrier during maintenance. Historical agent-owned hold metadata remains an existing trust limitation, not cryptographic proof of ownership.

The root worker, normal/boot signed apply and installer share the protected lock. Active, activating, deactivating or unresolved maintenance blocks conflicting agent replacement before it stops the agent. Manual/automatic updates also reserve the host and respect Docker work. A scheduled verifier or staged binary is not installation success: acknowledgement must match the expected digest and handoff timestamp, with the running binary verified after restart. A refused/deferred handoff keeps the agent alive and reports its real state.

Agent restart reattaches the same UUID, reserves the host and delivers the matching final result through the durable command outbox. Observer cancellation does not signal or relaunch the worker. A vanished worker is interrupted/unknown, never automatically replayed. A subsequent **explicit** request may first restore the prior durable terminal result or attempt bounded prior hold cleanup, then refuse fresh work and require operator review and another request. Do not interpret that recovery refusal as a completed repair/upgrade. Missing, unreadable or mismatched state is not permission to start over.

Two things can lead to a reboot after a successful update, both after result queuing. The scheduled patch policy reboots after proven reboot-class changes. A manual run with `reboot_if_required: true` reboots when a reboot is required after the run, whatever packages changed. Both need `commands.allow_reboot: true` on the agent. Repair, failed/uncertain outcomes and recovered results do not replay a reboot. See [Manual patch and reboot](../../README.md#manual-patch-and-reboot). Either reboot first waits up to 10 minutes for the dpkg lock and is skipped, with a warning event, if the lock stays held or its state is unknown (REBOOT-DPKG-001). See [Reboots and the dpkg lock](../../README.md#reboots-and-the-dpkg-lock). Durable intent prevents a duplicate after restart. Existing reboot privilege remains separate; host administrators and already privileged accounts can still interrupt the host.

## Root migration

Before production rollout, complete the real-systemd validation below. Then obtain and review the matching released `install.sh` and its signed release manifest through the established release trust process. The manifest includes the installer, both Linux helpers and fixed service. Verify with the pinned release key using an already trusted verifier; a newly downloaded binary cannot authenticate itself.

Run the reviewed installer explicitly as root, with the matching `--version` (without `v`) and **the existing server URL**. Preserve configuration and identity. Do not add `--bootstrap-key` for an ordinary migration: that flag intentionally resets enrollment state. No release version is prescribed here until the worker assets exist.

| Existing installation | Required action |
|---|---|
| New supported apt host | Install a matching signed release with all prerequisites present |
| Current hardened signed updater | Root re-run still required: both worker and lock-aware apply helper/policy/unit must be installed |
| Agent-only upgrade | No new root capabilities are granted; missing/old helper or unsafe policy refuses maintenance with doctor guidance |
| March-style root-shell sudo / blind boot copy / riot-owned executable | Explicit root migration replaces reviewed managed files with fresh signed root-owned inodes and signed boot verification; review retained administrator policy/drop-ins |
| Unsupported apt/systemd/sudo or unsafe privileged paths | Leave monitoring available; resolve compatibility or policy through an explicit administrator change, without an inline apt fallback |
| DNF / non-Linux | Existing supported behavior; no claim of detached apt recovery |

The installer authenticates all required assets before replacement, validates candidate/effective sudo policy and units, checks shared maintenance state and takes native apt/dpkg POSIX locks before stopping the agent. Busy package work or unsafe/unresolved state aborts. Backups preserve prior managed files; validation failure preserves/restores the managed policy. It does not remove unknown administrator rules. Use the printed backup path for review. Privileged assets are **not** refreshed by subsequent agent-only updates; root installation is required again when they change.

## Read-only verification and results

With patching enabled, run doctor as the service account (flags precede the subcommand):

```bash
sudo -u riot /usr/local/bin/riot-agent -config /etc/riot/agent.yaml doctor
```

The **Safe OS Maintenance** section checks trusted paths, supported versions, fixed unit/boot policy, exact effective sudo grants and lock-aware apply protocol. Root-run doctor lists privileges for `riot`, rather than treating root's capabilities as proof. Denial probes use `sudo -n -l` only; they never execute the listed commands. When `commands.allow_extra_updaters` lists an updater, doctor also prints an **Extra Updaters** section (see [Check with doctor](#check-with-doctor)). Doctor does not repair packages, start services, download helpers or overwrite state.

Administrators can inspect local evidence without starting maintenance:

```bash
sudo visudo -cf /etc/sudoers
systemctl show riot-maintenance.service -p ActiveState -p SubState -p Result
systemctl cat riot-maintenance.service
sudo journalctl -u riot-maintenance.service --no-pager
sudo cat /var/lib/riot-maintenance/current.json
```

Match the record `command_id` to the dashboard/API command before attributing a result. Records include phases, timestamps, outcome/exit status, interruption, hold cleanup and proven version changes. Command results use existing output redaction and delivery. Captured output is capped at 256 KiB with truncation marked; journald retains fuller local output subject to host journal policy and may contain operational details.

### History rotation, run limit and hold time (PATCH-DASH-001)

The helper keeps its history bounded by itself. After a run the directory holds at most **28 records and 10 MiB**, at every run limit. This replaces the earlier rule that history was never expired or deleted.

- **Two classes.** A record that provably did nothing is "quiet". Everything else, and every case of doubt, is "patch". A record is quiet only if all of these hold: the run was not interrupted and its output is complete; the `[configure]` section is empty; there is no `[repair]` section; no extra updater started; the line `[upgrade]` appears at most once and never in a `repair` record; if it appears, its section holds a line that reads, as a whole, `0 upgraded, 0 newly installed, 0 to remove and N not upgraded.`; and no line of the whole output says `A upgraded, B newly installed` unless it reads like that line, or `N not fully installed or removed.`. Text in the output can only move a record towards "patch", with one exception: a package script that already runs as root, on a host whose apt prints no summary line (apt with `quiet "2"` or newer), can print the zero summary line itself and so make its own run quiet. That script can already do far more as root; the class is a record-keeping rule, not a barrier. At a start the directory may keep at most 12 quiet records (2 MiB) and 15 patch records (6 MiB); the run then adds its own.
- **What quiet runs can remove.** Quiet runs together remove at most **one** patch record, and only if 16 were there. However many quiet runs follow, they remove no other, because the freed place stays free.
- **What `riot` can do.** The agent account can make a run that changes nothing count as a patch run, for example by taking the package lock for a moment (`apt-mark hold` and `unhold` are allowed through sudo) while the run executes `dpkg --configure -a`. Telling such runs apart would need trust in the text of a failed command. At the default limit a compromised agent can in this way push out all older records within about two hours. The rule "any doubt is patch" stays.
- **Never deleted.** The archive of the run that `current.json` names, and every record whose `updated_at` is recent (see "Recent" below). Order of deletion: records dated in the future first, then the oldest `started_at`, then the command ID.
- **Refusal.** If a class could only reach its limit by deleting a recent record, the start is refused with `maintenance history has no room`. Nothing is deleted, no record is written, one journal line says why, and the unit exits with an error. The agent then reports that the run ended without a validated terminal result. It ends by itself within the hour, or in less than a day if the clock went back, and it can last longer than that only if records are so large that the byte limit cannot be met at all.
- **Journal.** Each deletion first writes one line: `history removed id=<uuid> mode=<mode> outcome=<outcome> started=<time> sha256=<hash>`. If the line cannot be written, the record stays. Read them with `sudo journalctl -u riot-maintenance.service`. **Where the journal is kept only in memory, the lines, the hash included, are lost at a restart, and `riot` can reboot the host. A compromised agent can therefore remove the trace of its own runs on such a host.** The server knows only the commands it sent itself.
- **Going back to the previous helper.** Three runs of the previous helper succeed from a full history of this one, whatever the size of the records, and usually four. After that its own stop is back: 32 records, or 16 MiB. **Before going back, look for leftover temp files:** `sudo find /var/lib/riot-maintenance -maxdepth 1 -name '.record-*'`. The previous helper refuses every run while one is there (`unrecognized root state entry requires operator review`); the new helper ignores it silently, so nothing warns the owner. If one is listed, run the new helper once more when the file is more than an hour old, or let root delete it while `riot-maintenance.service` is not running.
- **Temp files** (`.record-<32 hex digits>`, left by a process that was killed while it wrote) are ignored by every reader and never cause a refusal. Each admitted run removes up to 1,024 of them, but only those that are regular, root-owned, single-link files more than an hour away from now. The directory is read in batches of 256 names. More than 256 other names (records, `current.json`, `update.json`) are refused for operator review; only root can create them.

**Recent.** A time is recent if it lies less than 60 minutes before or after the clock: 59:59 ago, now and 59:59 ahead are recent; 60:00 ago and 60:00 ahead are not. One function decides this for the run limit (the start of each run) and for the protection of records (their `updated_at`).

**Run limit.** At most N runs may start in any 60 minutes. Root counts the archives in `/var/lib/riot-maintenance/` whose `started_at` is recent, and the unfinished run if it has no archive yet. A start at exactly 60 minutes after the oldest counted run is allowed. The default is 12. The setting lives in `/etc/riot-maintenance/run-limit.json`:

```json
{"version":1,"max_runs_per_hour":12}
```

The file is root:root, mode 0644, one link, at most 512 bytes, exactly these two keys, plain digits. The range is 6 to 24. Only root on the host changes it (edit it in place; `install.sh` creates it only when it is missing and never rewrites or judges an existing one). A missing file or directory means 12. **Every other fault means 6**: a link, a foreign owner or writable mode, bad JSON, a wrong version, an unknown or repeated key, a value outside 6 to 24, or an unreadable file. The helper then writes one journal line `run limit setting /etc/riot-maintenance/run-limit.json is faulty: <reason>; 6 runs per hour apply`, and `riot-agent doctor` shows a warning. The fault never reaches the run output or the records. The same run limit applies to `full`, `security` and `repair`. Hold recovery never depends on the setting or the history: package holds are put back first.

**A limit above 12 can refuse earlier than it says.** The history cannot hold more than 12 quiet or 15 patch records from the last hour. With a setting above 12, a run is therefore refused with `maintenance history has no room` after **16** recent runs that changed something, or **13** that changed nothing, even when the limit is not yet reached. At 12 or below this does not happen with records of normal size. It can still happen with very large records (for example two quiet runs of 1.5 MB each, because a repository fills the output), and after a clock that went back; then it ends in less than a day.

**A clock that goes back.** The runs before the jump still count while they are less than 60 minutes ahead of the clock, so a jump of less than an hour cannot open the limit. Records that are an hour or more ahead do not count and are deleted first; they count again once the clock comes within an hour of them. A block lasts less than 2 hours of running time for each record, so patching never stops for good because of the clock. **What remains:** each jump of an hour or more admits at most N further runs, and records from before the jump lose their protection. `riot` cannot set the clock, but it can reboot a host that has no hardware clock and no saved time, and that can cause such a jump. The journal line for each deletion is written then too. A run that began ahead of the clock is closed with its own start time as `updated_at` and `finished_at`, so recovery cannot get stuck.

`riot-agent doctor` shows four states on a host where it can look: the file is valid and its value; the file is missing and 12 applies; the file is faulty and 6 applies; or the file cannot be read by this account (run doctor as root). The installer creates the file only where it sets up detached maintenance.

**Hold time.** The hold and unhold commands get a 10 s termination grace (they shared the package-run grace before), so within the 2 min cleanup budget a slow host has 1 min 45 s of work time.

### Check now (PATCH-DASH-001, slice 6)

Check now refreshes the package lists of one apt host and installs nothing. It is the command `os_check_updates`. Nothing in the dashboard, the schedule or the automatic patching runs it by itself: an automatic run still sends only `full`.

- **What root does.** The helper accepts request version 3 with mode `check` and runs exactly one command: `apt-get -o Acquire::Retries=0 -o APT::Update::Error-Mode=any update`. It changes no package, hold or configuration. If any list fails, the run is `failed`, the list age is not reset, and the output says so. The refresh is allowed only through a separate allow function for Check; the allow list of `full`, `security` and `repair` does not know it.
- **Where the records are.** Check records live in their own directory, `/var/lib/riot-maintenance-plan` (root:riot, mode 0750), not in `/var/lib/riot-maintenance`. A previous helper never finds a new entry in the old directory, and nothing in the new directory, damaged or missing, can stop `full`, `security` or `repair`. After a run the new directory holds at most 29 records and 8 MiB. A Check record is always quiet, with at most 24 KiB of output and 192 KiB per record. A damaged entry counts as one run at its file time towards the run limit. At most 256 names are read for that count. With more than 256 names, Check now is refused with a line in the root journal, `full`, `security` and `repair` still run, and the names add nothing to the run count.
- **Time.** 10 s prerequisites, 5 min refresh, 15 s to stop it, 15 s to finish: 5 min 40 s in all, against a root budget of 6 min, the agent's 9 min, the server's 15 min deadline and a 30 min queue.
- **Once in 10 minutes.** The server counts from the end of the last check. An attempt that the host refused counts as well. A check that is still queued or running counts as ending now, and a cancelled or expired one does not count. A second Check now within 10 minutes of that end is refused (HTTP 429 with `Retry-After`, "Checked recently. Try again in N minutes."). The server ignores any step an agent reports, and reads rows of the last 70 minutes. A last end that lies 10 minutes or more ahead of the server clock, after a clock that was set back, does not block. Root enforces its own 10 minutes from the start of the last check, which is earlier than its end, so when the server offers the button again root accepts the request too. Root also enforces the run limit of 12 per hour (setting in `/etc/riot-maintenance/run-limit.json`, see above).
- **Run limit.** Check now counts towards the run limit, also when root refuses it. With a limit of 6, which also applies while the setting is faulty, one check every 10 minutes uses the whole limit, and patching, automatic patching included, is then refused until an earlier run is an hour old.
- **Before the request is written.** The agent looks at `/var/lib/riot-maintenance-plan` with the helper's own tests and writes nothing: owner root, group of `riot`, mode exactly 0750, at most 256 names, each `running.json` or `<id>.json` with a valid record. A missing directory gives the "helper too old, re-run install.sh" refusal. A directory that is unsafe or damaged gives the failure "The records directory of the new actions needs review by root. Run riot-agent doctor." `riot-agent doctor` names the exact fault and file, or says to run it as root when the agent account cannot look. Patch everything and Repair are not affected by any of this.
- **A file the agent may not read.** A record or file in the records directory that the agent account may not read (permission denied) is not an unsafe or damaged directory: Check now goes on and root decides. Doctor says it cannot be read by this account and to run it as root. Every other fault stays unsafe or damaged.
- **A helper that does not answer.** When the question to the helper for its capabilities gets no answer (it takes more than 5 seconds, is killed, or cannot be started), the answer is never kept. Reports then list what the agent can send, because root decides again at each request, and Check now answers "The maintenance helper did not answer in time. Nothing was refreshed. Try again later." A real answer, an exit by itself or a missing helper is kept for 10 minutes.
- **An agent that stops during a check.** The agent keeps the command open and sends no result; after the restart it finds the record the helper wrote and reports it as it was recorded. A check that ran into the 9-minute limit of the agent is reported as failed with reason timeout.
- **Refusals.** Patching off on the agent, an old agent or helper, a host without apt, an offline host, another package operation running and the run limit each refuse with a plain sentence, and nothing is refreshed. The dashboard shows the server's own text next to the disabled button.
- **Another program's refresh.** One case remains: if another program on the host runs a partly failed refresh, old lists can still look new. Check now cannot see that.
- **Capabilities.** `riot-maintenance --capabilities` now prints `request-versions=1,2,3`. An older helper prints `1,2` and an older agent ignores the third value.

**Operator steps.** Re-run `install.sh` as root on each apt host once. It creates `/var/lib/riot-maintenance-plan` and installs the new helper; the sudoers rules are unchanged. An agent that is old needs only an agent update (the dashboard says so); a helper that is old needs the installer (the dashboard says so). Going back to the previous helper is safe: it never reads the new directory, which can stay in place.

### Security only (PATCH-DASH-001, slice 9)

Security only installs the pending updates that a security source offers, as far as rIOt can tell from the host's own package lists, and nothing else. It is the command `os_update` with `params` exactly `{"mode":"security_only"}`. It is the first run in which the root helper installs packages from a plan it made itself. The helper never reboots; the page says when a restart is waiting.

**What each action never does.** Security only never removes or downgrades a package, never installs a package that no target needs, never touches a kernel or GPU package, a held package or a package of an incomplete family, never starts the DietPi updater, never reboots, and never changes holds. Check now installs nothing. Automatic patching still sends only `full`.

- **Request version 4.** `riot-maintenance --capabilities` prints `request-versions=1,2,3,4`. A helper that prints `1,2,3` or `1,2` does not know the mode and root refuses it; a new agent then says the helper must be updated. Version 5 (Patch selected) and `packages` stay refused.
- **Steps, all under the three package locks.** Refresh the lists (a failed refresh refuses the run and puts the list times back), read the installed state, read apt's full simulation, read the security lists, choose the targets, prove that a second simulation of exactly those packages installs them and nothing else, download, install, verify, put the manual and auto marks back, close the locks, refresh again after the run, and only then write the final record. A step that finds anything it does not know refuses; there is no fallback to a full upgrade.
- **The install command.** It is the one command that changes packages. Next to the options of the other commands that name packages it carries `--trivial-only --no-remove -o Dpkg::Use-Pty=0`. With apt's default pty, apt runs dpkg in a process group of its own, which the helper's runner neither signals nor waits for; a stopped or timed-out install then left dpkg and the maintainer script running behind the record, holding the dpkg lock, so an immediate Repair package state failed after waiting 120 seconds. `Dpkg::Use-Pty=0` keeps dpkg in apt's own group, so the stop reaches it and the helper waits for it. The option is on the command line and wins over any host setting. It is on the new modes' install command only: the argv of Patch everything, the old `security` mode and Repair is unchanged, so after a stopped Patch everything dpkg can still run for a while, and a Repair started at once can fail until it ends (a separate story).
- **Which updates count as security.** An update counts only if apt's index data for it match the distribution's security archive for this release (origin, label, suite, codename and, where apt reports it, the `Signed-By` key), the host's own simulation would install that exact version, and the second simulation of exactly the chosen packages installs them and nothing else. rIOt does not check signatures itself; apt does that when it refreshes the lists. Nothing from a package, a list or a repository label reaches a command line: names come from apt's own output after a grammar check and are compared with the chosen set.
- **What is left out, and what the result says.** Kernel and GPU packages ("kernel/GPU"), held packages ("held"), a coupled family with a held, pinned or kept-back member or without every member it needs ("needs the rest of its family", with the member and its reason in brackets), a package that apt keeps back or that a pin holds back ("kept back by apt or held back by a pin"), a package of which only some installed architectures are offered, and anything that would remove a package. A package that a list offers that is not counted as security is named separately ("from a list that is not counted as security", with the source under "Not counted as security"). The first line of a result gives the number of security updates that were not installed and the way out, "Use Patch everything."; if every one of them is held it says so instead. The names follow on the line "Not installed:" (at most 10 are named in the text, at most 100 are kept in the record).
- **Result.** `installed` is written in one place, from a verified install of the open section. The first line reads "Installed N packages: name old -> new, ..." (ten changes, then "and N more"), or "Installed N packages. M security updates were not installed. Use Patch everything." with the changes on the second line. `nothing_to_do` reads "Nothing to do. No security updates are available." only when none are proven: nothing was left out, no list was dropped and every list was read to its end. Otherwise it says how many were not installed. The lines "Security lists from: SOURCE (signing key not named in the apt source)" and "Security lists from: SOURCE (this apt version does not report signing keys)" name the sources that were counted. The others are `installed_left_out`, `security_left_out`, `download_failed`, `install_failed`, `verify_failed` and the refusals; `install_failed` is also the step of an install that was cut short or could not be run, and its text says that packages may be partly installed. `verify_failed` reads "Failed: the result differs from the plan: NAMES. Use Repair package state." when the packages differ, and "Failed: the packages were installed, but the check afterwards did not finish. Use Repair package state." with the changes on the second line (or "rIOt could not read what was installed.") when the proof did not finish. An install that was stopped without a timeout because a process outlived apt says "was stopped before it ended", not "in time". The lines of a result are shown as lines on the device page.
- **Bounds.** The run ends by itself at 33 min 55 s and is stopped at 33 min 45 s, under the 35 min limit of the unit. The steps before the download have one deadline each (the first reads 15 s, the lists 30 s, the lock wait 2 min, the refresh 5 min, F 2 min, the targets 1 min, P 2 min), at most 13 min in all (14 min 30 s with pins; the design ceiling is 14 min 45 s). The download starts only if 15 min remain for the install; after the install 3 min 15 s remain for the verify and the marks. All times are measured with the monotonic clock, so a clock that is set back during a run cannot lengthen it. At most 110 packages (500 at most, and 600 s x 35 / (2 x 95 s) = 110 by the measured install time). A run that changed nothing keeps at most 24 KiB of output and 192 KiB per record; other runs 64 KiB and 1 MiB. At most 7, 8 or 9 apt commands, no retry, no loop. Names and versions from apt or from packages are cleaned of control and invisible characters before they reach a record, the journal, an event or the page.
- **A stop or a crash.** The records are written at each step. After a stop of the helper, dpkg and apt are not left running (see the install command), the locks are open file description locks and are free when the process ends, and the record says interrupted, never installed. A stop or a kill cannot put things back: a KILL after a good refresh leaves the new list time, and a stop in the middle of an install can leave packages marked as manually installed that were automatic before; the text of a stopped run says so, and `autoremove` later keeps those packages. An unfinished Security only run blocks the next one until Repair package state or Patch everything has run.
- **The agent.** The agent's own limit for the command is 34 min 55 s, longer than the longest run that ends by itself. If its wait ends earlier for another reason, the command is handed back as detached and recovered from root's record, as for Patch everything; the agent never makes up a result. A restart of the agent in any window of the run reports root's record for that command, because the in-flight marker keeps the mode and a Security only command is recovered only from the records directory of the new actions.
- **Which side is old.** The agent adds the marker `agent_security_only` to the actions it reports when the helper answered. A host whose helper answered with other actions but not version 4 is "helper too old"; a host whose agent reports no marker is "agent too old". Re-run `install.sh` as root for the first, update the agent for the second.
- **Every repository must be reachable.** Security only needs a refresh that ends without an error. A host with a repository that is permanently unreachable is refused with "The package lists could not be refreshed" and shows as Can't tell on the page; use Patch everything, or remove the repository.
- **Families and held members.** Kernel security fixes and Proxmox kernels need Patch everything. Coupled families (ZFS, boot loaders, kernel images with their modules) move as a whole. A held member blocks its family, also when that member is current and has no newer version; a pinned member blocks it too. Patch everything does not look at families and upgrades such a family in part, as it always did. DKMS modules, ZFS with `zfs-dkms` among them, need Patch everything.
- **Host settings that change what is possible.** A setting `quiet "2"` in the apt configuration removes the text that rIOt reads for some proofs, so more families count as incomplete; the result is then a refusal or "not installed", never a wrong approval. Moved apt directories refuse both new actions, except a moved `Dir::Cache` with the archives at the default place and both cache files switched off, as on DietPi.
- **`Signed-By`.** On apt 3 a security source can name its key (`Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg` in the `.sources` file). Then an imitation of the archive cannot get in by leaving the field out, and the result no longer says that the key is not named. On apt 2.x (Debian 12) apt never prints the field, so setting it does not help there, and the result says "this apt version does not report signing keys"; only the label of the source is then unproven, because Security only installs nothing that Patch everything would not install.
- **Rebuilt Raspberry Pi packages.** Packages that the Raspberry Pi repository rebuilt (versions such as `2.36-9+rpt2+deb12u14`) cannot be compared with the Debian lists. Security only does not cover them; the result says "Not compared: N packages are rebuilt by the Raspberry Pi repository. Use Patch everything for their updates." and "No security updates are available for the packages that could be compared."
- **A blocked `apt` and `dpkg`.** During a run another `apt` or `dpkg -i` reports a busy lock; apt names the holder as pid -1 or "unknown". `apt-mark hold` is refused as well.
- **Going back a release.** After a Security only run, the previous helper (v2.91.0, the release that has Check now) already has the records directory of the new actions and reads each file in it strictly. It does not know the fields of a Security only record, so it refuses Check now with `plan history entry ... is not usable: json: unknown field "plan"` (or another field; beside an unfinished Security only run it can also be `plan history entry "running.json" is not usable: unsupported plan request version or mode`) and writes no record, on every try. **Patch everything and Repair keep working**; so does the agent. To make Check now work again, root deletes the Security only records and nothing else, in this order:

  1. `systemctl is-active riot-maintenance` must print `inactive`. If it prints `active`, wait until the run has ended; deleting the files of a running run loses its result.
  2. If the last Security only run on the device page was stopped or did not finish, run Patch everything or Repair package state from the page first, to settle the package state, wait for it to end, and check step 1 again. Step 3 then clears the unfinished Security only marker (`running.json` of version 4) as well.
  3. Delete the records of version 4 (Security only) at the top level of the directory:

     ```bash
     sudo find /var/lib/riot-maintenance-plan -maxdepth 1 -type f -name '*.json' -exec grep -q '^{"version":4,' {} \; -delete
     ```

     It deletes only files that start with the version 4 bytes, so the records of Check now (version 3), a `running.json` of Check now and the history that the run limit counts stay. Run it only with the unit inactive (step 1): it also deletes the `running.json` of an unfinished Security only run, and that is only safe when no run is writing it. Nothing else needs to be done. No script or binary is needed. A helper from before v2.91.0 does not use the directory and is not affected. CI runs the real v2.91.0 helper through this sequence.
- **Operator steps.** Re-run `install.sh` as root on each apt host once, so the new helper is installed. Automatic patching still sends only `full`; Check now is not affected.

## Validation gate and remaining operational risks

QA exercised real Linux locks/process groups, observer death, signed installer/visudo/OpenSSL/systemd-analyze checks and isolated actual apt recovery/removal-refusal fixtures. Those containers did **not** run systemd as PID 1. Before production enablement, record a disposable supported systemd host's versions and test actual fixed-unit activation, harmless maintenance surviving agent stop/restart, same-UUID reconnect/result delivery, apply/boot refusal during active/deactivating cleanup, and runtime/TERM/KILL cgroup cleanup. Unit syntax validation does not establish those service lifecycle properties. See the [QA report](../qa/MAINT-RECOVERY-001-qa-report.md).

No-removal is not rollback. Trusted package scripts may restart services, migrate applications, change configuration or mounts; host OOM, power loss and root intervention can still interrupt work. Review application-specific recovery before authorizing a repair on a host with pending migrations.

Vermont's separate legacy privilege hardening was verified, but this new worker has not been deployed there by this story. Its pending OpenMediaVault writecache repair/migration has not been run. Neither implementation nor QA authorizes that package/storage-changing operation or an automatic release/deployment.
