import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../../api/client'
import { errorMessage } from '../../api/errors'
import { FLEET_UPDATES_KEY } from '../../hooks/useFleetUpdates'
import { normalizeStatus } from '../../utils/commandLifecycle'
import CommandProgress from '../docker/CommandProgress'
import { Button, ConfirmDialog } from '../ui'
import {
  AUTO_PATCH_CHECK_NOTE,
  REPAIR_DIALOG,
  REPAIR_NOT_UPDATED_NOTE,
  SECURITY_ONLY_DIALOG,
  refusalFromError,
  securityResultKind,
  unavailableText,
} from '../../utils/patchActions'
import type { Command, UpdateHost } from '../../types/models'

// PATCH-DASH-001 slices 6 and 9 (AD-012): the buttons of one host. Check now (slice 6) refreshes the
// package lists and installs nothing, so it is sent at once. Security only (slice 9) installs, so it
// asks first; so does Repair package state, which is shown only when the page suggests it. The server
// decides whether Security only is offered (ComputeActions); this component only shows that answer and
// never builds a refusal of its own. Every string from the server is a React text node, never HTML.

type Started = { kind: 'check' | 'security' | 'repair'; id: string }

const NOTICE_CLASS = 'break-words whitespace-pre-line rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-sm text-warn-fg'

/** The result line of a host action, or undefined for the default alert (a failure stays an alert). */
function resultLine(kind: Started['kind'], c: Command) {
  if (kind === 'check') return undefined
  if (kind === 'repair') {
    if (normalizeStatus(c.status) !== 'succeeded') return undefined
    return (
      <p role="status" className="break-words whitespace-pre-line text-sm" data-testid="repair-result">
        {c.result_msg} {REPAIR_NOT_UPDATED_NOTE}
      </p>
    )
  }
  // A step that says installed is a success only if the command itself succeeded; any other status is a
  // failure and keeps the alert, whatever step was reported.
  const result = normalizeStatus(c.status) === 'succeeded' ? securityResultKind(c.step) : null
  if (result === 'success') {
    return (
      <p role="status" className="break-words whitespace-pre-line text-sm" data-testid="security-result" data-kind="success">
        {c.result_msg}
      </p>
    )
  }
  if (result === 'notice') {
    return (
      <p role="status" className={NOTICE_CLASS} data-testid="security-result" data-kind="notice">
        {c.result_msg}
      </p>
    )
  }
  return undefined
}

export function UpdateActions({ host }: { host: UpdateHost }) {
  const queryClient = useQueryClient()
  const [started, setStarted] = useState<Started | null>(null)
  const [running, setRunning] = useState(false)
  const [dialog, setDialog] = useState<'security' | 'repair' | null>(null)
  const check = host.actions.check
  const security = host.actions.security_only
  const send = useMutation({
    mutationFn: () => api.sendCommand(host.device_id, 'os_check_updates', {}),
    onSuccess: command => {
      setStarted({ kind: 'check', id: command.id })
      setRunning(true)
    },
    // The answer of a refusal may have changed what the page should offer.
    onError: () => void queryClient.invalidateQueries({ queryKey: [FLEET_UPDATES_KEY] }),
  })

  const busy = send.isPending || running
  const checkBlocked = !check.available
  const securityBlocked = !security.available
  const checkReasonId = `check-now-reason-${host.device_id}`
  const securityReasonId = `security-only-reason-${host.device_id}`
  const refusal = send.isError ? (refusalFromError(send.error) ?? errorMessage(send.error)) : null
  const repairOffered = host.repair_suggested && host.status !== 'offline'

  const begin = (kind: 'security' | 'repair', command: Command) => {
    setStarted({ kind, id: command.id })
    setRunning(true)
  }

  return (
    <section aria-label="Actions for this host" className="space-y-2">
      <div className="flex flex-wrap items-center gap-3">
        <Button
          variant="secondary"
          size="sm"
          pending={send.isPending || (running && started?.kind === 'check')}
          pendingLabel="Checking…"
          aria-disabled={checkBlocked || undefined}
          aria-describedby={checkBlocked ? checkReasonId : undefined}
          className={checkBlocked ? 'opacity-50 cursor-not-allowed' : undefined}
          onClick={() => {
            // A button that cannot be used stays focusable, so its reason can be found by keyboard and
            // by a screen reader; it just does nothing.
            if (checkBlocked || busy) return
            send.mutate()
          }}
        >
          Check now
        </Button>
        <span className="text-xs text-text-muted">Refreshes the package lists. Installs nothing.</span>
      </div>
      {checkBlocked && (
        <p id={checkReasonId} className="break-words text-sm text-text-muted" data-testid="check-now-reason">
          {unavailableText(check)}
        </p>
      )}
      <div className="flex flex-wrap items-center gap-3">
        <Button
          variant="secondary"
          size="sm"
          pending={running && started?.kind === 'security'}
          pendingLabel="Installing…"
          aria-disabled={securityBlocked || undefined}
          aria-describedby={securityBlocked ? securityReasonId : undefined}
          className={securityBlocked ? 'opacity-50 cursor-not-allowed' : undefined}
          onClick={() => {
            if (securityBlocked || busy) return
            setDialog('security')
          }}
        >
          Security only
        </Button>
        <span className="text-xs text-text-muted">Installs the security updates it can prove, and nothing else.</span>
      </div>
      {securityBlocked && (
        <p id={securityReasonId} className="break-words text-sm text-text-muted" data-testid="security-only-reason">
          {unavailableText(security)}
        </p>
      )}
      {repairOffered && (
        <div className="flex flex-wrap items-center gap-3">
          <Button
            variant="secondary"
            size="sm"
            pending={running && started?.kind === 'repair'}
            pendingLabel="Repairing…"
            onClick={() => {
              if (busy) return
              setDialog('repair')
            }}
          >
            Repair package state
          </Button>
          <span className="text-xs text-text-muted">Finishes unfinished packages. Installs no pending update.</span>
        </div>
      )}
      {refusal && (
        <p role="alert" className="break-words rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-sm text-warn-fg">
          {refusal}
        </p>
      )}
      {host.auto_patch && (
        <p className="break-words text-xs text-text-muted" data-testid="check-now-autopatch-note">
          {AUTO_PATCH_CHECK_NOTE}
        </p>
      )}
      {started && (
        <CommandProgress
          key={started.id}
          deviceId={host.device_id}
          commandId={started.id}
          showActivityLink={false}
          renderResult={c => resultLine(started.kind, c)}
          onTerminal={() => {
            setRunning(false)
            void queryClient.invalidateQueries({ queryKey: [FLEET_UPDATES_KEY] })
          }}
        />
      )}
      <ConfirmDialog
        open={dialog === 'security'}
        title={`Install security updates on ${host.hostname}?`}
        message={
          <>
            {SECURITY_ONLY_DIALOG.map(sentence => (
              <span key={sentence} className="block">
                {sentence}
              </span>
            ))}
          </>
        }
        confirmLabel="Install security updates"
        pendingLabel="Starting…"
        onConfirm={() => api.sendCommand(host.device_id, 'os_update', { mode: 'security_only' })}
        onSuccess={command => begin('security', command)}
        onClose={() => setDialog(null)}
      />
      <ConfirmDialog
        open={dialog === 'repair'}
        title={`Repair the package state on ${host.hostname}?`}
        message={
          <>
            {REPAIR_DIALOG.map(sentence => (
              <span key={sentence} className="block">
                {sentence}
              </span>
            ))}
          </>
        }
        confirmLabel="Repair package state"
        pendingLabel="Starting…"
        onConfirm={() => api.sendCommand(host.device_id, 'os_update', { mode: 'repair' })}
        onSuccess={command => begin('repair', command)}
        onClose={() => setDialog(null)}
      />
    </section>
  )
}
