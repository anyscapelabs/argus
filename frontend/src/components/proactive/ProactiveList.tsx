import { useState } from 'react'
import { FiCheckCircle } from 'react-icons/fi'
import { useApproveProactive, useDismissProactive, useProactive, useUndoProactive } from '../../domains/proactive/hooks'
import ProactiveCard from './ProactiveCard'

// ProactiveList is the undecided queue. It is intentionally quiet when empty:
// the whole point of propose-first is that nothing happens without a card.
export default function ProactiveList({ agentID, heading = 'Waiting for you', limit }: { agentID: string; heading?: string; limit?: number }) {
  const { data = [], isPending, error } = useProactive(agentID)
  const approve = useApproveProactive()
  const dismiss = useDismissProactive()
  const undo = useUndoProactive()
  const [failed, setFailed] = useState<{ id: string; message: string } | null>(null)

  const run = async (id: string, action: () => Promise<unknown>) => {
    setFailed(null)
    try {
      await action()
    } catch (err) {
      setFailed({ id, message: err instanceof Error ? err.message : 'That did not work. Try again.' })
    }
  }

  const items = limit ? data.slice(0, limit) : data

  if (error) return <p role="alert" className="text-sm text-danger">Could not load suggestions right now.</p>
  if (isPending) return <div className="h-16 animate-pulse rounded-xl bg-secondary" />
  if (items.length === 0) {
    return (
      <div className="flex items-center gap-2 rounded-xl border border-secondary px-4 py-3 text-sm text-secondary">
        <FiCheckCircle size={14} className="text-success" />
        Nothing needs your approval right now.
      </div>
    )
  }

  const busy = approve.isPending || dismiss.isPending || undo.isPending

  return (
    <section className="flex flex-col gap-2">
      <div className="flex items-center justify-between">
        <h2 className="text-sm font-medium text-primary">{heading}</h2>
        <span className="text-xs text-secondary">{items.length} {items.length === 1 ? 'suggestion' : 'suggestions'}</span>
      </div>
      <div className="flex flex-col gap-2">
        {items.map((action) => (
          <ProactiveCard
            key={action.id}
            action={action}
            busy={busy}
            error={failed?.id === action.id ? failed.message : undefined}
            onApprove={() => void run(action.id, () => approve.mutateAsync(action.id))}
            onDismiss={() => void run(action.id, () => dismiss.mutateAsync(action.id))}
            onUndo={() => void run(action.id, () => undo.mutateAsync(action.id))}
          />
        ))}
      </div>
    </section>
  )
}
