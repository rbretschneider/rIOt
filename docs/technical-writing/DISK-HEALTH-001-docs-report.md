# Documentation Report

**Story ID:** DISK-HEALTH-001
**Title:** Drive health alerts that reach the phone and name the physical drive
**Author:** Technical Writer Agent
**Date:** 2026-12-24

---

## Artifacts Updated

| File | Change Type | Summary |
|------|-------------|---------|
| `README.md` | Updated | New "Drive Health Alerts" section under Alerting: the three default rules, behaviour notes (events always stored, silent baseline, missing needs history, durable repeats, 5-notification cap), migration behaviour for existing installs, drive labels and Forget, the 128-drive registry cap, and the registry API. Three rows added to the Dashboard API table. `hardware` collector row and note now name pending and offline-uncorrectable sectors and say older agents omit attribute 198. |
| `CHANGELOG.md` | Updated | Unreleased entries: three Added (rules and events, registry and device page and API, attribute 198), one Changed (SMART FAILED now notifies through a rule), one Fixed (cooldowns over 1 h were cut to about 1 h; retention is now 7 days). |

## Artifacts Reviewed and Not Changed

| File | Reason |
|------|--------|
| `internal/server/events/templates.go` | The "Always active — no rule required" SMART text is already replaced in this branch, and the two new templates have accurate descriptions. |
| `docs/ops/*.md` | No alert rule, metric or event type references. |
| Inline comments in changed Go files | Not changed; no code edits in scope for this pass. |

## Stale Content Found (Not Fixed)

| File | Issue | Recommended Action |
|------|-------|--------------------|
| `README.md` Alerting, "Threshold Alerts" and "State Alerts" | Neither lists the other default rules (for example Updates Available, Reboot Required) or says which rules are seeded. A reader cannot find the full default set. | Add a "Default rules" table in a separate pass. |
| `CHANGELOG.md` Unreleased | An `### Added` heading sits directly after the last Fixed bullet with no blank line, and older entries are very long. | Tidy formatting in isolation. |
| `README.md` Dashboard API table | Lists only a subset of device routes (for example no `/probes`). | Audit against `internal/server/router.go`. |

## Accuracy Flags

| Discrepancy | Location | Documented As |
|-------------|----------|---------------|
| ADD §3 says a missing finding repeats per the generator cooldown; the implementation uses durable columns, and a repeat absence inside the cooldown stores no event (QA N-2). | `internal/server/events/disk_alerts.go` | README says repeats survive restarts. The "no event inside the cooldown" detail is not documented. |
| ADD AD-007/FR-005 imply ineligible drives produce nothing; QA-1 fix (7797ee8) makes SMART FAILED on unregistered or serial-less drives still create an event. | `internal/server/diskhealth/evaluate.go` | README says such drives still create a SMART `FAILED` event. |
| Fresh-install migration path: `000038` inserts nothing when no rules exist and the seed supplies them (impl deviation 1). | `cmd/riot-server/migrations/000038_disk_drive_registry.up.sql` | README says "new install gets them with the other defaults". |
| Repeat intervals (1 h, 1 h, 24 h) are rule cooldowns. Without a matching rule, the same defaults apply to the stored event. | `events/disk_alerts.go` | README table lists the default rule values only. |

## Notes for Future Writers

- The README is the single reference for alerts and the API. There is no separate API or alert-rules page, and no OpenAPI file.
- The CHANGELOG puts the story ID in square brackets at the start of each bullet. Bold lead sentence for big features.
- Not verified by running: the label edit gesture (click, Enter or blur) and the Forget confirm come from the ADD and the component tests, not from a live UI session.
- Existing installs: users need no action for the rules. Agent update is optional and only adds attribute 198.
