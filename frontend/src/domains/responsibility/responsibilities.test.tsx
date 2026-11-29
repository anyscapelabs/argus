import { QueryClient, QueryClientProvider, QueryObserver } from '@tanstack/react-query'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, expect, it, vi } from 'vitest'
import { subscribeChatUnread, useUnreadStore } from '../chat/unread'
import { goals, flag, type ApprovalView, type Responsibility } from './api'
import { subscribeGoalEvents } from './hooks'
import ResponsibilitiesPanel from './ResponsibilitiesPanel'
import { ResponsibilityNotice } from './ResponsibilityCards'

const listeners = vi.hoisted(() => new Map<string, (event: { data: unknown }) => void>())
vi.mock('@wailsio/runtime', () => ({
  Events: { On: (name: string, fn: (event: { data: unknown }) => void) => {
    listeners.set(name, fn)
    return () => listeners.delete(name)
  } },
}))
function emit(name: string, data: unknown) { listeners.get(name)?.({ data }) }
afterEach(() => {
  listeners.clear()
  vi.restoreAllMocks()
  useUnreadStore.setState({ counts: {} })
})

const goal: Responsibility = {
  id: 'goal', agent_id: 'sara', title: 'Prepare outreach', goal: 'Save two drafts',
  status: 'active', status_reason: '', progress: { done: 1, target: 2, unit: 'drafts' },
  success_criteria: ['One document per draft'], next_action: '', next_run_at: null, deadline_at: null,
  budget: {}, tool_scope: [], runs_today: 1, runs_day: '', consecutive_failures: 0, spend_today_usd: 0,
  origin_message_id: 'reply', created_at: 1, updated_at: 1, completed_at: null, version: 1,
}

it('refreshes the emitting agent’s panel and cards without invalidating another agent or chat', async () => {
  const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } })
  const list = ['responsibilities', 'sara', 'list']
  const approval = ['responsibilities', 'sara', 'goal', 'approval', 'ap']
  const other = ['responsibilities', 'john', 'list']
  const chat = ['chat', 'sara', 'history']
  qc.setQueryData(list, [goal])
  for (const key of [approval, other, chat]) qc.setQueryData(key, [])
  const read = vi.spyOn(goals, 'List').mockResolvedValue([{ ...goal, status: 'completed', progress: { ...goal.progress, done: 2 } }])
  const stop = subscribeGoalEvents(qc)
  const observe = new QueryObserver(qc, { queryKey: list, queryFn: () => goals.List('sara', 'all') }).subscribe(() => {})
  const panel = () => renderToStaticMarkup(<QueryClientProvider client={qc}><ResponsibilitiesPanel agent="sara" /></QueryClientProvider>)
  try {
    expect(panel()).toContain('1 / 2 drafts')
    emit('responsibility:updated', { agent_id: 'sara', id: goal.id })
    await vi.waitFor(() => expect(panel()).toContain('View result'))
    expect(panel()).toContain('2 / 2 drafts')
    expect(read).toHaveBeenCalledTimes(1)
    expect(qc.getQueryState(approval)?.isInvalidated).toBe(true)
    for (const key of [other, chat]) expect(qc.getQueryState(key)?.isInvalidated).toBe(false)
    emit('responsibility:setting', true)
    expect(qc.getQueryData(['preferences', flag])).toBe(true)
    emit('responsibility:setting', false)
    expect(qc.getQueryData(['preferences', flag])).toBe(false)
  } finally { observe(); stop(); qc.clear() }
})

it('replays the original approval card from its stored decision and receipt', () => {
  const qc = new QueryClient()
  const raw = JSON.stringify({ kind: 'blocked', responsibility_id: 'goal', approval_id: 'ap' })
  const email = { from: 'me@example.com', to: ['john@example.com'], cc: ['ana@example.com'], subject: 'Next steps', body: 'The exact draft.', connection_id: 'gmail' }
  const card = (status: string, receipt = '') => {
    qc.setQueryData<ApprovalView>(['responsibilities', 'sara', 'goal', 'approval', 'ap'], { status, receipt, email })
    return renderToStaticMarkup(<QueryClientProvider client={qc}>
      <ResponsibilityNotice agent="sara" text="Waiting for approval" raw={raw} open={() => {}} reconnect={() => {}} />
    </QueryClientProvider>)
  }
  const pending = card('pending')
  for (const text of [email.from, ...email.to, ...email.cc, email.subject, email.body, '>Send<', '>Deny<']) expect(pending).toContain(text)
  for (const [status, receipt, text] of [
    ['denied', '', 'You declined'], ['expired', '', 'Approval expired'], ['revoked', '', 'Approval revoked'],
    ['failed', '', 'failed to send'], ['unknown', '', 'could not be confirmed'],
    ['sent', '', 'could not be confirmed'], ['sent', 'gmail-message-id', 'Email sent'],
  ]) {
    const settled = card(status, receipt)
    expect(settled).toContain(text)
    expect(settled).not.toContain('<button')
    if (!receipt) expect(settled).not.toContain('Email sent')
  }
  qc.clear()
})

it('counts a new off-screen notice once and leaves silent work and folded notices unread-neutral', () => {
  const stop = subscribeChatUnread('john')
  const notice = { agent_id: 'sara', kind: 'responsibility_notice' }
  for (const name of ['responsibility:run_started', 'responsibility:updated', 'responsibility:run_finished', 'approval.resolved']) {
    emit(name, { agent_id: 'sara' })
  }
  emit('chat:message', { ...notice, agent_id: 'john' })
  emit('chat:message', { agent_id: 'sara' })
  expect(useUnreadStore.getState().counts).toEqual({})
  emit('chat:message', notice)
  emit('chat:message', { ...notice, folded: true })
  emit('chat:message', { agent_id: 'sara', received: true, quiet: true })
  expect(useUnreadStore.getState().counts).toEqual({ sara: 1 })
  emit('chat:message', { agent_id: 'sara', received: true })
  expect(useUnreadStore.getState().counts).toEqual({ sara: 2 })
  stop()
  emit('chat:message', notice)
  expect(useUnreadStore.getState().counts).toEqual({ sara: 2 })
})
