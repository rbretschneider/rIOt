import { manualReasonText, manualUpdateSteps } from '../utils/manualUpdate'

// AGENT-UPDATE-001 (ADD 6.5): shown on a device page instead of an update
// button. Existing devices need no server address or key; the script reads the
// configuration already on the machine.

interface Props {
  osFamily?: string
  reason?: string
}

export default function ManualUpdate({ osFamily, reason }: Props) {
  const steps = manualUpdateSteps(osFamily)
  const why = manualReasonText(reason)
  return (
    <section
      aria-labelledby="manual-update-heading"
      data-testid="manual-update"
      className="rounded border border-warn-fg p-3 text-sm"
    >
      <h2 id="manual-update-heading" className="font-semibold text-warn-fg">Manual update</h2>
      <p className="mt-1 text-text-muted">This device cannot update its agent itself.</p>
      {why && <p className="mt-1 text-text-muted" data-testid="manual-update-reason">{why}</p>}
      {steps && (
        <ol className="mt-2 list-decimal space-y-2 pl-5 text-text">
          <li>
            Download <a className="underline" href={steps.downloadUrl} rel="noopener noreferrer">{steps.scriptName}</a>{' '}
            from the latest release into a folder only you can write to, not a shared one.
          </li>
          <li>
            {steps.shellLabel}, run:
            <pre className="mt-1 overflow-x-auto scrollbar-thin rounded bg-gray-800/50 p-2 font-mono text-xs">
              <code>{steps.command}</code>
            </pre>
          </li>
          <li className="text-text-muted">No server address or key is needed: the script uses the configuration already on the device.</li>
        </ol>
      )}
    </section>
  )
}
