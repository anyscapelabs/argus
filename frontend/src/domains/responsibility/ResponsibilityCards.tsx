import EmailDraftCard, { type EmailDraftStatus } from '../../components/chat/EmailDraftCard'
import { goals, readNotice, type ApprovalView } from './api'
import { useApproval, useGoalAction } from './hooks'

function draftStatus(view: ApprovalView, busy: boolean): EmailDraftStatus {
  if (view.receipt) return 'sent'
  switch (view.status) {
    case 'pending': return busy ? 'sending' : 'pending'
    case 'sending': case 'denied': case 'failed': return view.status
    default: return 'unknown'
  }
}

export function ApprovalContent({ view, busy, onSend, onDeny }: { view: ApprovalView; busy: boolean; onSend: () => void; onDeny: () => void }) {
  if (view.status === 'expired' || view.status === 'revoked') return <p className="text-sm text-secondary">Approval {view.status}.</p>
  return <EmailDraftCard draft={{ ...view.email, to: view.email.to ?? [], cc: view.email.cc ?? [] }} status={draftStatus(view, busy)} onDeny={onDeny} onSend={onSend} />
}

export function ResponsibilityApprovalCard({ agent, goal, id }: { agent: string; goal: string; id: string }) {
  const query = useApproval(agent, goal, id)
  const action = useGoalAction(agent)
  return <div>{query.data && <ApprovalContent view={query.data} busy={action.isPending} onSend={() => action.mutate(() => goals.Approve(id))} onDeny={() => action.mutate(() => goals.Deny(id))} />}
    {!query.data && !query.error && <p>Loading approval…</p>}
    {(query.error || action.error) && <p role="alert">{String(query.error || action.error)}</p>}</div>
}

const shell = 'rounded-xl border border-secondary bg-secondary p-3 text-sm'
export function ResponsibilityCancelledCard({ text }: {text: string}) { return <p className={shell}>{text}</p> }
export function ResponsibilityBlockedCard({ text, label, onFix, disabled }: {text: string; label: string; onFix: () => void; disabled?: boolean}) {
  return <div className={shell}><p>{text}</p><button className="mt-2 underline" disabled={disabled} onClick={onFix}>{label}</button></div>
}
export function ResponsibilityNotice({ agent, text, raw, open, reconnect }: { agent: string; text: string; raw?: string; open: () => void; reconnect: () => void }) {
  const c = readNotice(raw)
  const action = useGoalAction(agent)
  if (c?.kind === 'blocked' && c.approval_id) return <ResponsibilityApprovalCard agent={agent} goal={c.responsibility_id} id={c.approval_id} />
  if (c?.kind === 'cancelled') return <ResponsibilityCancelledCard text={text} />
  if (c?.kind === 'digest') return <ResponsibilityBlockedCard text={text} label="View responsibilities" onFix={open} />
  if (c?.kind === 'blocked') return <><ResponsibilityBlockedCard text={text} label={c.reason === 'reconnect' ? 'Reconnect' : 'Resume'} disabled={action.isPending} onFix={c.reason === 'reconnect' ? reconnect : () => action.mutate(() => goals.Resume(c.responsibility_id))} />{action.error && <p role="alert">{String(action.error)}</p>}</>
  return <p className={shell}>{text}</p>
}
