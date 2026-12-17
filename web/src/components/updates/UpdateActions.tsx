import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../../api/client'
import { errorMessage } from '../../api/errors'
import { FLEET_UPDATES_KEY } from '../../hooks/useFleetUpdates'
import CommandProgress from '../docker/CommandProgress'
import { Button } from '../ui'
import { AUTO_PATCH_CHECK_NOTE, refusalFromError, unavailableText } from '../../utils/patchActions'
import type { UpdateHost } from '../../types/models'

// PATCH-DASH-001 slice 6 (AD-012): the buttons of one host. Slice 6 has Check now: it refreshes the
// package lists and installs nothing, so it is sent at once, with no confirmation. The server decides
// whether it is offered (ComputeActions); this component only shows that answer and never builds a
// refusal of its own. Every string from the server is a React text node, never HTML.

export function UpdateActions({ host }: { host: UpdateHost }) {
  const queryClient = useQueryClient()
  const [commandId, setCommandId] = useState<string | null>(null)
  const [running, setRunning] = useState(false)
  const check = host.actions.check
  const send = useMutation({
    mutationFn: () => api.sendCommand(host.device_id, 'os_check_updates', {}),
    onSuccess: command => {
      setCommandId(command.id)
      setRunning(true)
    },
    // The answer of a refusal may have changed what the page should offer.
    onError: () => void queryClient.invalidateQueries({ queryKey: [FLEET_UPDATES_KEY] }),
  })

  const blocked = !check.available
  const busy = send.isPending || running
  const reasonId = `check-now-reason-${host.device_id}`
  const refusal = send.isError ? (refusalFromError(send.error) ?? errorMessage(send.error)) : null

  return (
    <section aria-label="Actions for this host" className="space-y-2">
      <div className="flex flex-wrap items-center gap-3">
        <Button
          variant="secondary"
          size="sm"
          pending={busy}
          pendingLabel="Checking…"
          aria-disabled={blocked || undefined}
          aria-describedby={blocked ? reasonId : undefined}
          className={blocked ? 'opacity-50 cursor-not-allowed' : undefined}
          onClick={() => {
            // A button that cannot be used stays focusable, so its reason can be found by keyboard and
            // by a screen reader; it just does nothing.
            if (blocked || busy) return
            send.mutate()
          }}
        >
          Check now
        </Button>
        <span className="text-xs text-text-muted">Refreshes the package lists. Installs nothing.</span>
      </div>
      {blocked && (
        <p id={reasonId} className="break-words text-sm text-text-muted" data-testid="check-now-reason">
          {unavailableText(check)}
        </p>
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
      {commandId && (
        <CommandProgress
          key={commandId}
          deviceId={host.device_id}
          commandId={commandId}
          showActivityLink={false}
          onTerminal={() => {
            setRunning(false)
            void queryClient.invalidateQueries({ queryKey: [FLEET_UPDATES_KEY] })
          }}
        />
      )}
    </section>
  )
}
