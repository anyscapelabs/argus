import { FiCheck } from 'react-icons/fi'
import { IoAdd } from 'react-icons/io5'
import type { MCPConnectRequestView, MCPConnectState } from '../../domains/mcp/api'

type Props = {
  request: MCPConnectRequestView
  state: MCPConnectState
  error?: string
  onConnect: () => void
  onDeny?: () => void
  onCancel: () => void
  onManage?: () => void
  denyLabel?: string
  className?: string
  variant?: 'list' | 'chat'
}

export default function MCPConnectCard({ request, state, error, onConnect, onDeny, onCancel, onManage, denyLabel, className, variant = 'list' }: Props) {
  const waiting = state === 'authorizing'
  const failed = state === 'failed'
  const connected = state === 'connected'
  return (
    <div className={`group flex w-full min-h-10 items-center gap-3 rounded-xl bg-transparent p-2 transition-colors ${variant === 'chat' ? 'border border-secondary' : 'border border-transparent hover:bg-secondary'} ${className ?? 'max-w-sm'}`.trim()}>
      <div className="h-10 w-10 overflow-hidden rounded-lg">
        <img
          src={request.icon || `/${request.server_id}.png`}
          alt={request.server_name}
          className="h-full w-full object-cover"
        />
      </div>
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-sm font-medium text-primary">{request.server_name}</span>
        <span className="line-clamp-1 text-xs font-medium text-secondary">
          {waiting
            ? 'Finish signing in in your browser...'
            : failed
              ? error || 'Could not connect'
              : request.description || 'Connect this integration'}
        </span>
      </div>
      {connected ? (
        onManage ? (
          <button
            type="button"
            onClick={onManage}
            className="cursor-pointer rounded-full px-2 py-1 text-sm font-medium text-secondary hover:bg-hover-secondary hover:text-primary"
          >
            Manage
          </button>
        ) : (
          // The card stays on screen after a successful sign-in and the action
          // pill keeps its place, so nothing shifts under the chat.
          <span
            aria-label="Connected"
            title="Connected"
            className="flex h-7 w-7 items-center justify-center rounded-full bg-accent text-accent-foreground"
          >
            <FiCheck size={14} />
          </span>
        )
      ) : waiting ? (
        <button onClick={onCancel} className="cursor-pointer rounded-full px-2 py-1 text-sm font-medium text-secondary hover:text-primary">
          Cancel
        </button>
      ) : (
        <div className="flex items-center gap-2">
          {onDeny ? (
            <button onClick={onDeny} className="cursor-pointer rounded-full px-2 py-1 text-sm font-medium text-secondary hover:text-primary">
              {denyLabel ?? (failed ? 'Dismiss' : 'Deny')}
            </button>
          ) : null}
          <button
            type="button"
            onClick={onConnect}
            aria-label={failed ? 'Retry' : 'Connect'}
            title={failed ? 'Retry' : 'Connect'}
            className="flex h-7 w-7 cursor-pointer items-center justify-center rounded-full bg-hover-secondary text-primary hover:bg-tertiary"
          >
            <IoAdd size={16} />
          </button>
        </div>
      )}
    </div>
  )
}
