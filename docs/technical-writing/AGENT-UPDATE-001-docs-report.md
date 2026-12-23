# Documentation Report
**Story ID:** AGENT-UPDATE-001
**Author:** Technical Writer Agent
**Date:** 2026-12-16
**Branch / HEAD at start:** claude/inspiring-kepler-3dd941 @ 5ba492e (QA verdict PASS WITH NOTES)

## Artifacts Updated

| File | Change Type | Summary |
|------|-------------|---------|
| README.md, "Self-update on macOS and Windows" | Rewritten | The section now starts with "One-time move from today's layout": server first, then numbered steps for macOS and for Windows (what to download, where to put it, the one command, a good result, what to do on exit 4). New-device setup, options, exit codes and the time bounds follow in "Set up a new device and script reference". Repetition removed: the 15 minute bound and the "do not close" notice were each said twice. Wording matches the code now: "normally ends within 15 minutes", the exit-1 row covers "too little time" and "trial gave no result in time", the Windows `icacls` step is for a Command Prompt, a running service is not touched. Headings and phrases the docs tests pin are kept |
| README.md, config table | Updated | New row `agent.update_confirm_minutes` (default 5, range 2 to 7, macOS and Windows only) |
| README.md, "Agent Auto-Update and Release Signing" | Updated | A note at the top says the section describes Linux and points to the macOS and Windows section |
| README.md, "Building from Source" | Updated | `make build-agent-all` also builds the three launchers; the stale line "update verifier is not part of make build-agent-all" is corrected (it is a prerequisite); how to build one launcher; new table of the `riot-launcher` commands and exit codes |
| README.md, "Testing" | Updated | New "Self-update tests" part: which tests run anywhere, what the end-to-end tests do, the guard conditions and why they refuse outside a GitHub runner, the `SKIP` rule of the workflow, the build tag, run time, when CI runs them |
| README.md, release signing (maintainers) and "Releasing" | Updated | Launchers and the two scripts in the build, stamp, gate and asset lists; the release gate runs before signing; the release waits for the end-to-end tests |
| CHANGELOG.md | Updated | The `Fixed` entry of this story (fixes to code never released) is folded into the `Added` entry, which now states the post-QA behaviour: bounds, exit-4 commands, "do not close", owner Administrators, trial with no result, uninstall during a trial, the guard, `make build-agent-all`. Line ends kept (CRLF) |
| scripts/install-macos.sh, scripts/install-windows.ps1 | Inline comments only | "Bounded to 8 minutes" corrected to 2 minutes (the constant is `IDLE_BUDGET_SECONDS`/`IdleBudgetSeconds` = 120); "ends within 15 minutes" now says "normally". No behaviour change |
| docs/technical-writing/AGENT-UPDATE-001-docs-report.md | Created | This report |

## Verification

| Check | Result |
|---|---|
| Every number in the README section (150 s, 2 min, 7 min, 900 s, 3 starts, pause 1 to 60 s, 60 s settle, confirm 2 to 7 default 5, once a minute task, 5 MiB logs) read against both scripts, `internal/launcher/config.go`, `internal/launchproto/proto.go`, `internal/agent/config.go` | Agrees |
| Exit-4 commands: three `icacls` lines in `Write-FolderHelp`; `chown root:wheel`, `chmod -N`, `chmod go-w` in `unsafe_folder` | Agree with README |
| "Do not close" text, final line `Done. rIOt agent <version> is managed by riot-launcher.`, `Nothing to do` | Agree |
| Trial gives no result (`wait` exit 12) in the upgrade case | Agrees (commit 607890e) |
| Uninstall during a trial | Agrees (commit 5ba492e); uninstall file list read in `internal/launcher/uninstall.go` |
| `go test -count=1 ./scripts/` | ok |
| No script, launcher or agent was run. No real host, address, key or person in the new text |

## Stale Content Found (Not Fixed)

| File | Issue | Recommended Action |
|------|-------|--------------------|
| README.md | No "Requirements" (pinned versions), "Getting Started", "Environment Variables" or "Project Structure" sections as the writer standard asks. Only "Requires Go 1.24+ and Node.js 20+" in the build section | A separate documentation pass |
| README.md, manual install (Linux/macOS list, "Run the agent") | Steps 2 to 4 describe a hand install for Linux; the macOS rows of the table lead to a device that shows "Manual update" | Add one sentence per system after the move text is released |
| CONTRIBUTING.md | Does not exist | Create (see earlier reports) |
| docs/ | No document describes the launcher state machine, the file contract (`launcher.json`, `confirm.json`, `uninstall.json`) or the folder layout for developers. ADD sections 6 and 7 are the only source | Write `docs/ops/launcher.md` from the ADD after the first release has run in the field |

## Accuracy Flags

| Discrepancy | Location | Documented As |
|-------------|----------|---------------|
| `ExitOlder = 6` is defined but no launcher command returns it. Exit 6 ("release older than the installed agent") comes from the scripts only | `internal/launcher/cli.go` L32 | README says exit 6 is returned by the install scripts only. Not changed |
| The scripts do not stop or remove a Windows service (NSSM, `sc.exe`) of a hand installation. A move on such a machine could start a second agent | `scripts/install-windows.ps1` (no service handling); README L596 still suggests NSSM for a hand install | README tells the reader to stop and remove the service first. Behaviour not verified on a real machine |
| QA N-01: the 15 minutes are not a hard bound (`stage` and `check` on macOS have no own limit) | `scripts/install-macos.sh` | README and comments say "normally ends within 15 minutes" |
| QA D-03: a disabled Windows task also stays off after a reboot if the window is closed | `Write-DoNotClose` prints only "run this script again" | README says "also after a restart of the machine". The script text itself does not |
| The exit-4 commands on Windows are printed only when the named item is under `%ProgramData%\riot` or `C:\Program Files\riot`; on macOS only for the agent's own folders | `Write-FolderHelp`, `unsafe_folder` | README says so |

## Notes for Future Writers

- `scripts/self_update_docs_test.go` pins headings and phrases of the README section (`#### Set up`, `#### One-time move from today's layout`, `folder that only you can write to`, `once a minute`, `Do not use them`, `riot-launcher.exe`). Change a heading only together with that test.
- The section must end before `### Known limitations`. Developer parts live in "Building from Source", "Testing" and "Releasing", not in the section.
- CHANGELOG.md has CRLF line ends in the working tree and LF in the repository (autocrlf). `sed -i` on it keeps what it finds. README.md and the scripts are LF. `grep -c $'\r'` on Windows Git Bash is not reliable; count with `tr -cd '\r' < file | wc -c`.
- The scripts are signed byte for byte. A comment change in them is safe, but the release stamps them, so test them with `go test ./scripts/`.
