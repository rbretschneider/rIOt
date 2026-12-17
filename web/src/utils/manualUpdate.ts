// AGENT-UPDATE-001: a device that cannot update its agent itself shows "Manual
// update" and the steps for its system instead of an update button.

export type ManualSystem = 'macos' | 'windows'

// The fixed address of the latest release; the script is downloaded from here
// into the operator's own folder (security review SEC-002 item 4).
const LATEST = 'https://github.com/rbretschneider/rIOt/releases/latest/download'

export interface ManualUpdateSteps {
  system: ManualSystem
  systemLabel: string
  scriptName: string
  downloadUrl: string
  /** Exactly what is typed; the shell that runs it is named in `shellLabel`. */
  command: string
  shellLabel: string
}

const STEPS: Record<ManualSystem, ManualUpdateSteps> = {
  macos: {
    system: 'macos',
    systemLabel: 'macOS',
    scriptName: 'install-macos.sh',
    downloadUrl: `${LATEST}/install-macos.sh`,
    command: 'sudo /bin/bash ./install-macos.sh',
    shellLabel: 'In Terminal, in that folder',
  },
  windows: {
    system: 'windows',
    systemLabel: 'Windows',
    scriptName: 'install-windows.ps1',
    downloadUrl: `${LATEST}/install-windows.ps1`,
    command: 'powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File .\\install-windows.ps1',
    shellLabel: 'In an Administrator PowerShell, in that folder',
  },
}

/** Steps for a system, or null when the system has no install script (Linux updates itself). */
export function manualUpdateSteps(osFamily: string | undefined): ManualUpdateSteps | null {
  if (osFamily === 'macos' || osFamily === 'windows') return STEPS[osFamily]
  return null
}

const REASON_TEXT: Record<string, string> = {
  no_launcher: 'The agent was not started by the rIOt launcher, so it cannot swap itself for a new version.',
  launcher_too_old: 'The installed launcher is older than this agent needs.',
  unsafe_folder: 'A folder the agent update uses can be changed by other users, so self-update is switched off for safety.',
  unknown: 'The agent reported that it cannot update itself, without a known reason.',
}

/** Plain words for a reason token; empty when the agent reported none. Unknown tokens read as "unknown". */
export function manualReasonText(reason: string | undefined): string {
  if (!reason) return ''
  return REASON_TEXT[reason] ?? REASON_TEXT.unknown
}

interface BulkAnswer {
  sent?: number
  skipped?: number
  manual?: number
}

/** The toast text of a bulk agent update. Fields a server before this story lacks count as 0. */
export function bulkUpdateMessage(r: BulkAnswer): string {
  const parts = [`${r.sent ?? 0} sent`]
  if ((r.skipped ?? 0) > 0) parts.push(`${r.skipped} skipped (offline)`)
  if ((r.manual ?? 0) > 0) parts.push(`${r.manual} skipped (manual update)`)
  return parts.join(', ')
}

/** Devices of a version row that can be sent a command (count minus manual). */
export function updatableCount(v: { count: number; manual?: number }): number {
  return Math.max(0, v.count - (v.manual ?? 0))
}
