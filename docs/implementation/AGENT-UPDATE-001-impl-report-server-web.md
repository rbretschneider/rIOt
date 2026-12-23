# AGENT-UPDATE-001 implementation report: server and dashboard (Developer B)

Story: AGENT-UPDATE-001. Scope: ADD Section 4 Developer B; contracts 5, 6.4, 6.5; AC-026 to AC-029 and the server half of AC-041.

## Built

| File | Action |
|---|---|
| `internal/models/self_update_capability.go` | Decision rule `ManualUpdate`, `StoredSelfUpdate` (reason list, 64-byte limit), `Device.SetSelfUpdate`, `Device.ComputeManualUpdate` |
| `internal/models/device.go` | Stored fields (`json:"-"`) and computed `manual_update`, `manual_update_reason` |
| `cmd/riot-server/migrations/000037_device_self_update.{up,down}.sql` | Two columns, CHECK on `self_update`; down drops both |
| `internal/server/db/device_repo.go` | Columns in Create, Update and the three scan sites (GetByID, List, ListByVersion), `manual` per version in AgentVersionSummary |
| `internal/server/handlers/handlers.go` | Registration overwrites the capability (new and re-registration), so the broadcast carries the computed fields |
| `internal/server/handlers/commands.go` | 422 body of 6.4 for `agent_update` on a manual device, no command row, also offline |
| `internal/server/handlers/fleet.go` | Bulk update: manual devices get no command, counted in `manual`, not in `skipped`, included in `total` |
| `internal/testutil/mocks.go` | Mock repo computes the fields and the per-version count |
| `web/src/utils/manualUpdate.ts`, `web/src/components/ManualUpdate.tsx` | Reason texts, steps, toast text, panel |
| `web/src/pages/{DeviceDetail,FleetOverview}.tsx`, `pages/settings/AgentManagement.tsx` | Panel instead of button, numbers minus manual, "N manual update", toast |
| `web/src/api/{client,demo-client,demo-data}.ts`, `web/src/types/models.ts` | New fields and types; demo device `desktop-dev` is a manual Windows device |

Checks of the brief:
- Operator paths that create `agent_update`: only `SendCommand` and `BulkUpdateAgents` (verified by searching all callers of `Dispatch`; `auto_update.go` sends `docker_update` and `os_update`; `reinstall_repo.go` and `self_update_repo.go` insert records of the agent's own or the installer's update, not commands).
- Scan and insert sites: `devices` is read only in `device_repo.go` (three scans) and written in Create and Update; `ListDevices` and `GetDevice` embed `models.Device`, so the computed fields appear there. `FleetUpdateInput` does not embed a device and needs no change.
- Old combinations: old agent sends no field, stored as not reported, manual only on macOS and Windows; old server ignores the agent's field; the web treats missing `manual*` fields as 0 or false.
- Dashboard text follows SEC-002 item 4 (download into the operator's own folder, fixed address, exact commands) and SEC-008 (existing devices need no server address or key; no key is shown).

## Deviations

1. The AgentManagement tests are in `AgentManagement.manual.test.tsx`, not in the existing `AgentManagement.test.tsx` (a new file avoids changing a CRLF file that holds other stories' tests). Names carry the AC ids.
2. `manual_update_reason` is always present in the JSON (empty string when not reported), not omitted.
3. The key-file wording of SEC-008 is not in the dashboard text: it only says no server address or key is needed for existing devices, as the brief states.

## Results

- `go build ./...`: clean. `go vet` on models, server, testutil, cmd/riot-server: clean.
- `go test ./...`: all packages ok except `scripts` (`TestMaintenanceReleaseChecksums`: manifest 20 assets, want 25), which belongs to Developer C's unfinished asset list.
- Postgres tests (`device_self_update_pg_test.go`) ran against a throwaway `postgres:16` container (removed afterwards): all five pass, including migration down to 36 and up again, and the check that the SQL condition equals `models.ManualUpdate` over 12 combinations.
- `npx tsc --noEmit`: clean. `npm run test:run`: 153 files, 2680 tests pass.

## Notes for QA

- A macOS or Windows device whose `os_family` is still empty (before its first telemetry) counts as updatable until telemetry sets the family.
- The download link is dead until a release contains the scripts.
