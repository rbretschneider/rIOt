import { describe, expect, it } from 'vitest'
import { bulkUpdateMessage, manualReasonText, manualUpdateSteps, updatableCount } from './manualUpdate'

describe('AC-028: manual update steps per system', () => {
  it('macOS: fixed release address, and exactly the command of the security review', () => {
    const s = manualUpdateSteps('macos')!
    expect(s.downloadUrl).toBe('https://github.com/rbretschneider/rIOt/releases/latest/download/install-macos.sh')
    expect(s.command).toBe('sudo /bin/bash ./install-macos.sh')
  })

  it('Windows: fixed release address, and exactly the PowerShell command', () => {
    const s = manualUpdateSteps('windows')!
    expect(s.downloadUrl).toBe('https://github.com/rbretschneider/rIOt/releases/latest/download/install-windows.ps1')
    expect(s.command).toBe('powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File .\\install-windows.ps1')
    expect(s.shellLabel).toContain('Administrator PowerShell')
  })

  it('Linux and unknown systems have no steps', () => {
    expect(manualUpdateSteps('linux')).toBeNull()
    expect(manualUpdateSteps(undefined)).toBeNull()
  })

  it('never asks for a server address or a key', () => {
    for (const os of ['macos', 'windows']) {
      const s = manualUpdateSteps(os)!
      expect(s.command).not.toMatch(/--server|-Server|--key|-Key|bootstrap/i)
    }
  })
})

describe('AC-028: reason texts', () => {
  it.each(['no_launcher', 'launcher_too_old', 'unsafe_folder', 'unknown'])('%s has plain words', token => {
    const text = manualReasonText(token)
    expect(text.length).toBeGreaterThan(20)
    expect(text).not.toContain('_')
  })

  it('is empty when no reason was reported, and reads as unknown for a token it does not know', () => {
    expect(manualReasonText('')).toBe('')
    expect(manualReasonText(undefined)).toBe('')
    expect(manualReasonText('<b>x</b>')).toBe(manualReasonText('unknown'))
  })
})

describe('AC-027: bulk update numbers and toast', () => {
  it('shows "3 sent, 2 skipped (manual update)" and also with 0 sent', () => {
    expect(bulkUpdateMessage({ sent: 3, skipped: 0, manual: 2 })).toBe('3 sent, 2 skipped (manual update)')
    expect(bulkUpdateMessage({ sent: 0, skipped: 0, manual: 2 })).toBe('0 sent, 2 skipped (manual update)')
  })

  it('keeps the offline text and counts missing fields of an older server as 0', () => {
    expect(bulkUpdateMessage({ sent: 2, skipped: 1 })).toBe('2 sent, 1 skipped (offline)')
    expect(bulkUpdateMessage({})).toBe('0 sent')
  })

  it('updatable = count minus manual, never below 0, and count alone on an older server', () => {
    expect(updatableCount({ count: 5, manual: 2 })).toBe(3)
    expect(updatableCount({ count: 5 })).toBe(5)
    expect(updatableCount({ count: 1, manual: 4 })).toBe(0)
  })
})
