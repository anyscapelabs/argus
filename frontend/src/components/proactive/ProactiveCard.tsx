import { FiCheck, FiRotateCcw, FiX } from 'react-icons/fi'
import { confidenceLabel, kindLabel, type ProactiveView } from '../../domains/proactive/api'

type Props = {
  action: ProactiveView
  busy?: boolean
  error?: string
  onApprove: () => void
  onDismiss: () => void
  onUndo: () => void
}

// ProactiveCard shows one proposal. The two verbs are deliberately "Do it" and
// "No thanks"; nothing here hides what will happen, and an applied action keeps
// an Undo until its applier no longer has a recipe.
export default function ProactiveCard({ action, busy = false, error, onApprove, onDismiss, onUndo }: Props) {
  const applied = action.status === 'applied'
  const undone = action.status === 'undone'
  const confidence = confidenceLabel(action.confidence)

  return (
    <div className="flex w-full flex-col gap-2 rounded-xl border border-secondary bg-secondary p-3">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="text-xs font-medium uppercase tracking-wide text-secondary">{kindLabel(action.kind)}</div>
          <div className="mt-0.5 break-words text-sm font-medium text-primary">{action.title}</div>
        </div>
        <span className={`shrink-0 text-xs ${confidence.tone}`}>{confidence.label}</span>
      </div>
      {action.detail && <p className="break-words text-sm text-secondary">{action.detail}</p>}
      {error && <p role="alert" className="text-xs text-danger">{error}</p>}
      <div className="flex items-center justify-end gap-2">
        {applied || undone ? (
          <span className="flex items-center gap-1 rounded-full bg-tertiary px-3 py-1 text-xs font-medium text-secondary">
            <FiCheck size={12} />
            {undone ? 'Undone' : 'Done'}
          </span>
        ) : (
          <>
            <button
              type="button"
              onClick={onDismiss}
              disabled={busy}
              className="flex items-center gap-1 rounded-full px-3 py-1 text-sm font-medium text-secondary transition-colors hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
            >
              <FiX size={12} />
              No thanks
            </button>
            <button
              type="button"
              onClick={onApprove}
              disabled={busy}
              className="flex items-center gap-1 rounded-full bg-accent px-3 py-1 text-sm font-medium text-accent-foreground transition-colors hover:bg-hover-accent disabled:cursor-not-allowed disabled:opacity-50"
            >
              <FiCheck size={12} />
              Do it
            </button>
          </>
        )}
        {applied && (
          <button
            type="button"
            onClick={onUndo}
            disabled={busy}
            className="flex items-center gap-1 rounded-full px-3 py-1 text-sm font-medium text-secondary transition-colors hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
          >
            <FiRotateCcw size={12} />
            Undo
          </button>
        )}
      </div>
    </div>
  )
}
