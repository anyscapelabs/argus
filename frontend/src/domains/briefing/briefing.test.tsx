import type { ReactElement } from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import { briefings, discussionFile, type Detail, type SettingsView } from './api'
import BriefingCard from './BriefingCard'
import BriefingSettings from './BriefingSettings'
import { subscribeBriefings } from './hooks'

const listeners = vi.hoisted(() => new Map<string, () => void>())
vi.mock('@wailsio/runtime', () => ({ Events: { On(name: string, fn: () => void) { listeners.set(name, fn); return () => listeners.delete(name) } } }))
vi.mock('../../../bindings/github.com/anyscapelabs/argus/Services/Briefing/service.js', () => ({
  Get: vi.fn(), DraftOffer: vi.fn(), Settings: vi.fn(), SaveSettings: vi.fn(), MarkRead: vi.fn(), BriefNow: vi.fn(),
}))

const cleanups: (() => void)[] = []
async function mount(ui: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  const stop = subscribeBriefings(qc)
  let tree!: ReactTestRenderer
  await act(async () => { tree = create(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>) })
  cleanups.push(() => { act(() => tree.unmount()); stop(); qc.clear() })
  return tree
}
afterEach(() => { while (cleanups.length) cleanups.pop()!(); vi.clearAllMocks() })
const button = (tree: ReactTestRenderer, label: string) => tree.root.findAllByType('button').find(b => b.children.join('') === label)

it('replays in fixed section order, marks read, and routes an offer to a draft only after a click', async () => {
  const data: Detail = {
    summary: { id: 'brief_1', date: '2026-11-30', timezone: 'UTC', trigger: 'scheduled', status: 'ready', read: false },
    content: { opening: 'Good morning.', attention: [{ fact_ids: ['g1'], headline: 'Quotation', detail: 'John asks about Friday.' }],
      handled: [{ fact_ids: ['a'], line: '1 document saved' }], noticed: [{ fact_ids: ['g1'], line: 'You could reply to John.', offer: 'draft_reply' }] },
    snapshot: { since: 1, through: 2, opening: 'Good morning.', handled_count: 1, pack: [], proof: { g1: ['g1'], a: ['doc'] }, method: 'template', unavailable: [] },
    text: 'Good morning.\n\nQuotation John asks about Friday.', facts: [], drafts: {},
  }
  vi.mocked(briefings.Get).mockResolvedValue(data)
  vi.mocked(briefings.MarkRead).mockResolvedValue(undefined)
  vi.mocked(briefings.DraftOffer).mockImplementation(() => {
    vi.mocked(briefings.Get).mockResolvedValue({ ...data, summary: { ...data.summary, read: true }, drafts: { g1: 'r_draft' } })
    listeners.get('briefing:updated')?.()
    return Promise.resolve('r_draft') as ReturnType<typeof briefings.DraftOffer>
  })
  const open = vi.fn(), discuss = vi.fn()
  const tree = await mount(<BriefingCard tenant="tenant" id="brief_1" onSource={open} onDiscuss={discuss} />)
  await vi.waitFor(() => expect(button(tree, 'Plan a reply')).toBeDefined())
  expect(tree.root.findAllByType('h4').map(h => h.children.join(''))).toEqual(['Needs your attention', 'While you were away, Argus handled 1 thing', 'One thing I noticed'])
  expect(briefings.MarkRead).toHaveBeenCalledWith('brief_1')
  expect(briefings.DraftOffer).not.toHaveBeenCalled()
  await act(async () => button(tree, 'Plan a reply')!.props.onClick())
  expect(briefings.DraftOffer).toHaveBeenCalledWith('brief_1', 'g1', 'draft_reply')
  await vi.waitFor(() => expect(button(tree, 'View suggested goal')).toBeDefined())
  act(() => button(tree, 'View suggested goal')!.props.onClick())
  expect(open).toHaveBeenCalledWith({ kind: 'responsibility', id: 'r_draft', agent: 'default' })
  act(() => button(tree, 'Discuss in chat')!.props.onClick())
  const shown = discuss.mock.calls[0][0] as Detail
  const attachment = discussionFile({ ...shown, snapshot: { ...shown.snapshot, method: 'private audit data' } })
  expect(attachment.name).toBe('briefing-2026-11-30.txt')
  expect(await attachment.text()).toContain('John asks about Friday.')
  expect(await attachment.text()).not.toContain('private audit data')
  expect(briefings.BriefNow).not.toHaveBeenCalled()
})

it('saves a new wall time as soon as it changes', async () => {
  const initial: SettingsView = { preferences: { enabled: true, time: '08:00', days: ['mon'], sources: ['calendar'], delivery: 'desktop', when_empty: 'skip' },
    timezone: 'UTC', connected: [], next_at: Date.UTC(2026,10,30,8) }
  vi.mocked(briefings.Settings).mockResolvedValue(initial)
  vi.mocked(briefings.SaveSettings).mockImplementation(p => {
    vi.mocked(briefings.Settings).mockResolvedValue({ ...initial, preferences: p })
    return Promise.resolve() as ReturnType<typeof briefings.SaveSettings>
  })
  const tree = await mount(<BriefingSettings tenant="tenant" connect={vi.fn()} />)
  await vi.waitFor(() => expect(tree.root.findAllByProps({ type: 'time' })).toHaveLength(1))
  act(() => tree.root.findByProps({ type: 'time' }).props.onChange({ target: { value: '11:30' } }))
  await vi.waitFor(() => expect(briefings.SaveSettings).toHaveBeenCalledWith({ ...initial.preferences, time: '11:30' }))
})

it('disables the calendar source when no calendar is connected', async () => {
  const initial: SettingsView = { preferences: { enabled: true, time: '08:00', days: ['mon'], sources: ['calendar'], delivery: 'desktop', when_empty: 'skip' },
    timezone: 'UTC', connected: [], next_at: Date.UTC(2026,10,30,8) }
  vi.mocked(briefings.Settings).mockResolvedValue(initial)
  const tree = await mount(<BriefingSettings tenant="tenant" connect={vi.fn()} />)
  await vi.waitFor(() => expect(tree.root.findAllByProps({ role: 'switch' }).length).toBeGreaterThan(0))
  const calendar = tree.root.findAllByProps({ role: 'switch' }).find(s => s.props['aria-label'] === 'Calendar')!
  expect(calendar.props.disabled).toBe(true)
  expect(tree.root.findAllByType('button').filter(b => b.children.join('') === 'Connect')).toHaveLength(1)
})
