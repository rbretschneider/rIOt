# Formal Requirements Document

- **Story ID:** AGENT-UPDATE-001
- **Title:** The agent updates itself on macOS and Windows, with an automatic way back
- **Author:** Business Developer Agent
- **Date:** 2026-12-16
- **Status:** DRAFT. No interview was held. Open points are settled by the safest simple default (Section 10), for the owner's review in the PR.
- **Base:** main at 9e4a224 (v2.90.0)

## 1. Executive Summary

Linux agents install new signed releases by themselves. Agents on macOS and Windows cannot, so someone has to replace them by hand. This story lets them update themselves with the same mandatory signature check. A new version must prove that it works. If it does not, the previous version returns without help. Devices that cannot do this yet are shown as "Manual update" with the steps to follow. One script per system installs, moves an existing installation once, and upgrades. Linux does not change.

## 2. Background

- The signed update path of AGENT-HARDEN-001 uses Linux-only tools. On macOS and Windows it cannot finish.
- macOS agents run as root from a launchd entry. Windows agents run as SYSTEM from a scheduled task. Neither has a tested way back after a bad version.
- The dashboard offers "Update Agent" and bulk update for these devices although the update cannot succeed.
- The macOS agent log is never rotated. Removing an agent from the dashboard does not know launchd or the scheduled task.
- The release version is not part of the signed material, so a forged server could offer an older, genuinely signed release under a newer number (AGENT-HARDEN-001 AD-010).

## 3. Actors

| Actor | Description | Permissions |
|---|---|---|
| Operator | Uses the dashboard; runs the script on a device | Dashboard login; root or Administrator on the device for the script |
| Agent | Checks for, downloads and verifies updates; reports results | As today: root (macOS), SYSTEM (Windows) |
| Launcher | The part on the device that keeps the agent running, swaps versions and rolls back | Root or SYSTEM; no network listener, no dashboard access |
| Server | Offers releases, sends commands, shows state | As today; untrusted for the content of an update |
| Release workflow | Builds and signs releases | Holds the existing signing key |

**Definitions.** *Swap:* the new agent takes the place of the current one. *Trial:* the time from the first start of the new version until it is confirmed or rolled back. *Confirmed:* FR-014 is met. *Automatic path:* the agent's own check every 6 hours. *Managed device:* macOS or Windows with an agent started by a suitable launcher. *Manual device:* a macOS or Windows device that is not managed. *Failed version:* a version that was rolled back.

## 4. Functional Requirements

**A. Update and verification (macOS and Windows)**
- **FR-001:** A managed device must install a newer release through the automatic path when `agent.auto_update` is on, and through an `agent_update` command, with no action on the device.
- **FR-002:** Before every swap, the Ed25519 signature over the release checksum list must be verified with the existing release key, and the new agent's SHA-256 must equal the entry for exactly this system and architecture. No setting, command or server answer may switch this off.
- **FR-003:** The bytes that are verified must be the bytes that are installed. A file changed after the download or after a check must be refused.
- **FR-004:** The update must be refused, with no swap, when the signature is wrong or missing, the checksum list or its entry is missing, the hash differs, or a file is over its size limit.
- **FR-005:** Before every swap, the folders and files that the agent and launcher are loaded from, and every parent folder, must be writable only by root (macOS) or SYSTEM, Administrators and TrustedInstaller (Windows). Otherwise, or when this cannot be determined, the update must be refused.
- **FR-006:** A target that is older than or the same as the running version, or whose version cannot be read, must be refused before the swap.
- **FR-007:** Any other doubt before the swap (no usable copy of the current agent, not enough disk space, unreadable state) must mean no swap. The current agent keeps running.
- **FR-008:** Only one update may be in progress on a device.

**B. Restart, confirmation and rollback**
- **FR-009:** After a swap the new version must start without help. The agent must also be started again after any exit, including a normal exit with code 0, with a growing, limited pause between starts.
- **FR-010:** At most one agent and one launcher may run on a device. The agent must not keep running when its launcher has ended.
- **FR-011:** The previous version must be restored and started when, during the trial, the new version (a) crashes or exits repeatedly, (b) does not reach the server in time, (c) cannot be started, or (d) reports a version other than the target.
- **FR-012:** A machine restart, power loss or kill of the agent or launcher at any moment must leave a complete, startable agent in place. Afterwards the update must continue to exactly one end: confirmed or rolled back.
- **FR-013:** If the restored version does not start either, the device must keep trying it with the limited pause and must not swap again without a new update.
- **FR-014:** An update is confirmed only when the server has accepted a registration or heartbeat from the new process, that process reports exactly the target version and is the verified file, and it then stays up for the settle time.
- **FR-015:** Exactly one previous agent must be kept after an update. Older copies, staged files and temporary files must be removed.
- **FR-016:** A rolled-back version must be remembered across restarts. The automatic path must not try it again, and must send no update event about it, until a newer version is offered.
- **FR-017:** An operator's `agent_update` command may try a failed version again, with all checks and a new trial. A confirmed update clears the memory.
- **FR-018:** An update or rollback must not change the configuration file or the device identity.

**C. Events and results**
- **FR-019:** "Completed" (event or command result) must not be sent before the update is confirmed. Until then a command stays pending.
- **FR-020:** After a rollback, exactly one "failed" must be recorded for the attempt, with the reason in plain words, the version that failed and the version now running. It is an event on the automatic path and the command result for a command.
- **FR-021:** A refusal before the swap must be reported as "failed" with its reason. On the automatic path, the same refusal of the same version must be reported only once, also across restarts.
- **FR-022:** An agent on a manual device must send no update events on the automatic path; it writes one log line per process start. It must refuse an `agent_update` command with a message that names the manual update.

**D. Capability, bulk update and dashboard**
- **FR-023:** On every registration, the agent must report whether it can update itself and, if not, a short reason (for example no launcher, launcher too old, unsafe folder).
- **FR-024:** For agents that report nothing, the server must treat macOS and Windows as manual, and Linux and unknown systems as today.
- **FR-025:** Bulk update must send no command to manual devices and must return how many were skipped. The dashboard must show that count, also when every device was skipped.
- **FR-026:** For a manual device the dashboard must show "Manual update" in place of the update button, with the reason if known and the steps for that system. The numbers on "Update Agents" and "Update All" must not include manual devices.
- **FR-027:** The server must refuse a single `agent_update` request for a manual device with the same explanation, and create no command.

**E. Install, one-time move and upgrade script (one per system)**
- **FR-028:** One script per system must do a fresh install, move today's installed layout to the new one, and upgrade the launcher later. It must detect which of these applies.
- **FR-029:** The script must run without prompts or windows. Missing input or missing root/Administrator rights must end it with a clear message, a non-zero exit code and no change.
- **FR-030:** The script must verify the launcher, the agent and itself against the signed checksum list before it changes anything. A copy that was not published with a release must refuse to install.
- **FR-031:** An existing configuration and device identity must stay unchanged; the device must appear as the same device.
- **FR-032:** Running the script again with nothing to do must succeed and change nothing. Running it again after an interruption must finish the work or restore the old state.
- **FR-033:** The script must install into folders that satisfy FR-005 on every supported system, including Intel Macs where `/usr/local` is writable by a user.
- **FR-034:** If the launcher or the first agent does not work, the script must restore the former start entry and agent, start it, and exit non-zero with the reason. The first agent must pass the same trial as any update.
- **FR-035:** The one-time move may install the same version that is already running. The script must refuse an agent older than the installed one.

**F. Settings, removal, Linux and documentation**
- **FR-036:** `agent.auto_update` must keep its meaning. One new optional setting, the confirmation time, must default to 5 minutes. Values outside 2 to 7 minutes must be set to the nearest limit, with one log line.
- **FR-037:** "Uninstall" from the dashboard must end with no agent and no launcher running on macOS and Windows, and none may start after a machine restart. It must work during a trial and must not cause a rollback. If it cannot finish, the result must say so.
- **FR-038:** On Linux, the update path, its events, installer, privileges and dashboard behaviour must not change.
- **FR-039:** README and CHANGELOG must describe the setup, the one-time move, the setting, the way back, where the logs are, what uninstall leaves behind, and the limits in Section 9.

## 5. Non-Functional Requirements

- **NFR-001 [Security]:** No new signing key, certificate authority or trusted party. The launcher must take nothing from the network or the server as an instruction. State, staged files and logs must be writable only by the accounts in FR-005.
- **NFR-002 [Security]:** Scripts, logs, events and results must not contain the device key or registration key.
- **NFR-003 [Bounded size]:** Agent download at most 64 MiB, checksum list and signature at most 1 MiB each. On disk: one current agent, one previous agent and at most one staged update.
- **NFR-004 [Bounded logs]:** The agent and launcher logs must each stay within 5 MiB plus one old file of the same size, on both systems, also when the agent crashes in a loop.
- **NFR-005 [Bounded attempts]:** At most 3 starts of the new version per trial, counted across machine restarts. The pause between starts is at most 60 seconds.
- **NFR-006 [Bounded time]:** Settle time 60 seconds, inside the confirmation time. Without a machine restart, an update is confirmed, or the previous version is started again, at most 1 minute after the confirmation time ends. Time while the machine is off does not count. The script ends within 15 minutes.
- **NFR-007 [Availability]:** A successful update interrupts monitoring for at most 60 seconds under normal conditions.
- **NFR-008 [Compatibility]:** Old agents with a new server, and new agents with an old server, must keep registering and reporting. Only the features of this story may be missing.
- **NFR-009 [Headless]:** Nothing in this story may open a window or prompt on a device.
- **NFR-010 [Test safety]:** Tests that install, swap or remove must refuse to run outside a GitHub Actions runner without an explicit flag. No test may touch a real installation or use the real signing key.
- **NFR-011 [Proof]:** The end-to-end criteria marked **(CI)** must run on macOS and Windows runners with the real scripts, the real launchd or Task Scheduler, real agent builds, a test key and a stub server. A failure must block the merge and the release.

## 6. Business Rules

- **BR-001:** Any doubt means no swap. A working old agent is better than an uncertain new one.
- **BR-002:** The dashboard never claims success before it is proven, and never offers an action that cannot work.
- **BR-003:** A failure is told once, not every 6 hours.
- **BR-004:** A person may retry what the automatic path has given up on.

## 7. Data Requirements

| Data | Where | Rule |
|---|---|---|
| Update state | Device | Target and previous version, hash, starts used, time used, attempt or command reference. Survives restarts. One record, overwritten. |
| Failed version | Device | One entry (version, reason, time). Replaced by a newer failure; cleared by a confirmed update. |
| Capability | Registration | Yes or no, plus a reason from a fixed list. The server treats it as untrusted input; an unknown reason is shown as "unknown". |
| Skipped count | Bulk update answer | Whole number, 0 or more. |

| State | Event | Next state |
|---|---|---|
| Idle | Verified newer release staged | Ready |
| Ready | Any check fails | Idle (refused, "failed" reported) |
| Ready | All checks pass, swap done | Trial |
| Trial | FR-014 met | Idle (confirmed, "completed" reported) |
| Trial | FR-011 case, or NFR-005 or NFR-006 limit reached | Idle (rolled back, version remembered, "failed" reported) |
| Ready, Trial | Machine restart or kill | Same state, continued |
| Any | Uninstall | Removed |

## 8. Acceptance Criteria

Unless stated, "device" means a managed macOS or Windows device, and each criterion holds on both. **(CI)** is defined in NFR-011.

**Update and verification**
- **AC-001 (CI)** [FR-001, FR-009, FR-014, FR-019]: Given version N runs and N+1 is offered, when the automatic path or an `agent_update` command runs, then N+1 runs without any action on the device, and one "completed" is sent only after confirmation.
- **AC-002 (CI)** [FR-002, FR-003, FR-004]: Given the staged agent is changed by one byte after the download, when the swap is due, then it is refused, N keeps running, and "failed" names the hash.
- **AC-003 (CI)** [FR-002, FR-004]: Given a checksum list signed with another key, then the update is refused and N keeps running.
- **AC-004** [FR-002, FR-004]: Given in turn no signature, no checksum list, no entry for this system, and only an entry for another architecture, then each is refused with its own reason.
- **AC-005 (CI)** [FR-005]: Given a program folder, or in a second run its parent, that an ordinary user can write to, when an update is due, then it is refused with a reason that names the folder.
- **AC-006** [FR-006]: Given targets that are older, the same, and unreadable as a version, then each is refused before any swap.
- **AC-007** [FR-004, FR-007, NFR-003]: Given in turn a download over 64 MiB, a full disk, and a current agent that cannot be copied, then no swap happens and no partial file remains.
- **AC-008** [FR-008]: Given an update in progress, when a second one is requested, then it does not start and the first is not disturbed.

**Restart, confirmation and rollback**
- **AC-009 (CI)** [FR-009]: Given a running agent, when it exits with code 0 and later with code 1, then it runs again each time.
- **AC-010 (CI)** [FR-010]: Given the launcher is killed, then its agent ends too, and after the system restarts the launcher exactly one of each runs.
- **AC-011 (CI)** [FR-011, FR-020, NFR-005]: Given N+1 crashes at start, then after at most 3 starts N runs again, and exactly one "failed" names the crash, N+1 and N.
- **AC-012 (CI)** [FR-011, FR-020, NFR-006]: Given N+1 runs but never reaches the server, then N runs again at most 1 minute after the confirmation time, and one "failed" gives that reason.
- **AC-013** [FR-011]: Given a correctly signed N+1 that the system cannot start, then N runs again and "failed" says it could not be started.
- **AC-014** [FR-011, FR-014]: Given an older, genuinely signed release offered as N+1, when it starts and reports its own version or does not confirm, then N is restored.
- **AC-015** [FR-014]: Given N+1 reaches the server and exits 30 seconds later, then that start is not confirmed and no "completed" is sent.
- **AC-016 (CI)** [FR-012]: Given the launcher is killed during the trial, when the system starts it again, then the update ends confirmed for a good N+1 and rolled back for a bad one.
- **AC-017** [FR-012, NFR-005]: Given an interruption after each single step of swap and rollback, when the launcher starts again, then a complete agent is present every time, one end state is reached, and the starts used are not reset.
- **AC-018** [FR-013]: Given the restored N also fails to start, then it is retried with a pause of at most 60 seconds and no other swap happens.
- **AC-019** [FR-015]: Given three confirmed updates in a row, then exactly one previous agent and no staged or temporary file remain.
- **AC-020 (CI)** [FR-016]: Given N+1 was rolled back, when the automatic check runs again, also after a restart, then nothing is installed and no update event is sent. When N+2 is offered, it is tried.
- **AC-021** [FR-017]: Given N+1 is a failed version, when the operator sends `agent_update`, then it is tried again with all checks; if confirmed, the memory is empty.
- **AC-022** [FR-018]: Given an update and a rollback, then configuration and identity files are byte-for-byte unchanged.

**Events, capability and dashboard**
- **AC-023** [FR-019, FR-020]: Given an `agent_update` command that ends in a rollback, then it stays pending during the trial and then ends "failed" once with the reason, never "completed".
- **AC-024** [FR-021]: Given the same refusal at three automatic checks with a restart in between, then one "failed" event exists.
- **AC-025** [FR-022]: Given a new agent started without a launcher, when four automatic checks pass, then no update event is sent and one log line exists. An `agent_update` command is refused with the manual update message.
- **AC-026** [FR-023, FR-024]: Given agents that report yes, report no with a reason, and report nothing on macOS, Windows, Linux and an unknown system, then the first, the Linux and the unknown one are updatable, and the others are manual.
- **AC-027** [FR-025]: Given 3 updatable and 2 manual devices online, when bulk update runs, then 3 commands are created and the dashboard shows 2 skipped. With only manual devices, 0 commands are created and the count is shown.
- **AC-028** [FR-026]: Given a manual macOS and a manual Windows device, then each shows "Manual update" with its own steps and no update button, and neither is in the numbers on "Update Agents" and "Update All".
- **AC-029** [FR-027]: Given a manual device, when a single update is requested through the API, then it is refused with the explanation and no command exists.

**Script**
- **AC-030 (CI)** [FR-028, FR-029, FR-033, NFR-009]: Given a clean machine, when the script runs with all input and no terminal, then it exits 0, the device registers, no prompt appears, and the folders satisfy FR-005.
- **AC-031 (CI)** [FR-028, FR-031, FR-035]: Given today's installed layout with the same agent version, when the script runs, then the device is managed, keeps its identity and configuration byte for byte, and only the new start entry is active.
- **AC-032 (CI)** [FR-034]: Given today's layout and, in turn, a launcher that does not come up and a first agent that fails its trial, then the former agent runs from its former start entry and the script exits non-zero.
- **AC-033** [FR-030]: Given in turn a changed launcher, agent, script and signature, and an unpublished script from the repository, then each run exits non-zero before any change.
- **AC-034 (CI)** [FR-032]: Given a finished installation, when the script runs again, then it exits 0 and files, start entry and running process are unchanged. Given a run killed halfway, the next run finishes or restores.
- **AC-035** [FR-029, FR-035, NFR-002]: Given in turn missing rights, missing server address and an older agent release, then the script exits non-zero with no change, and no output contains a key.
- **AC-036 (CI)** [FR-028, FR-031]: Given an older launcher, when the script of a newer release runs, then the launcher is upgraded and the agent runs with the same identity.

**Settings, removal, Linux and limits**
- **AC-037** [FR-001, FR-036]: Given confirmation times of none, 1, 4 and 60 minutes, then 5, 2, 4 and 7 minutes are used. With `auto_update` off, the automatic path installs nothing.
- **AC-038 (CI)** [FR-037]: Given a managed device, idle and in a second run during a trial, when the operator uninstalls it from the dashboard, then no agent or launcher runs after 2 minutes, and starting the system's start entries again starts none.
- **AC-039** [FR-038]: Given the Linux update, event, installer and dashboard tests from before this story, then all pass unchanged.
- **AC-040** [NFR-004]: Given an agent that writes 50 MiB of log output and crashes in a loop, then each log stays within 5 MiB plus one old file.
- **AC-041** [NFR-008]: Given an old agent with the new server, and a new agent with an old server, then both register and send telemetry.
- **AC-042 (CI)** [FR-009, NFR-011]: Given a swap on macOS arm64, then the new agent has no quarantine flag and a valid ad hoc signature, and it starts.
- **AC-043** [NFR-010]: Given no GitHub Actions runner or no explicit flag, when the end-to-end tests are started, then they stop before any change.
- **AC-044** [FR-039]: Given README and CHANGELOG, when read, then every item of FR-039 is present.

## 9. Out of Scope

- Apple or Microsoft code signing and notarization.
- A launcher that updates itself. It changes only through the script.
- Running the agent as a Windows service.
- Operating system patching on macOS and Windows.
- Windows on arm64.
- Any change to Linux, and putting the version into the signed material.
- A rollback after an update was confirmed, or on the operator's request.

## 10. Decisions and Assumptions

- **D-01:** If the server is down for the whole confirmation time, a good version is rolled back and remembered as failed. This is accepted: the operator can retry, and the next release is tried anyway.
- **D-02:** The confirmation time ends at 7 minutes so that the result normally fits the server's existing 9 and 10 minute limits. A result that arrives later is handled as today.
- **D-03:** A refusal before the swap does not make a failed version, because the version never ran. It is checked again every 6 hours but reported once.
- **D-04:** A machine restart during a trial counts as one of the 3 starts. Several restarts can therefore roll back a good version.
- **D-05:** Only a person's command may retry a failed version. If a server schedule can start `agent_update`, it counts as the automatic path.
- **D-06:** An older, genuinely signed release can run for at most one trial before it is rolled back (AC-014). Preventing even that needs the version in the signed material.
- **D-07:** The operator trusts the script because it comes from the project's release page over HTTPS. Its checks protect everything downloaded after that.
- **D-08:** Agents already installed on macOS and Windows cannot be changed from the server. They may send their present failure events until the script is run once; FR-022 applies from this release on.
- **D-09:** Uninstall guarantees that nothing runs or starts. Files may remain, and the README lists them.
- **D-10:** CI proves macOS on arm64. Intel Macs are built and covered by the unit tests only.

## 11. Open Questions for the Architect

- **Q-1:** Can a server schedule start `agent_update`, and can the agent tell it from a person's command (D-05)?
- **Q-2:** Can the capability be stored or derived without a database migration?
- **Q-3:** Does a slow download plus a 7 minute trial fit the 9 minute command limit, or must the range be smaller?

## 12. Dependencies

- AGENT-HARDEN-001 (release key, signed checksum list), EXPECT-002 and EXPECT-007 (update events, references and windows).
- The release workflow, which must publish the launcher and scripts and must keep the order of the checksum list that older agents rely on.
- PATCH-DASH-001 runs in parallel; its files must not be changed by this story.
