import { useState } from 'react'
import { useInfiniteQuery } from '@tanstack/react-query'
import { goals, type Responsibility, type Run } from './api'
import { useGoals, useGoal, useGoalAction } from './hooks'
import { ResponsibilityApprovalCard } from './ResponsibilityCards'
import { lastActiveLabel, nextFireLabel } from '../../lib/time'

const labels: Record<string, string> = { draft: 'Suggested goal', active: 'In progress', waiting: 'Waiting', waiting_approval: 'Needs approval', blocked: 'Needs your attention', paused: 'Paused', completed: 'Completed', cancelled: 'Stopped' }
const button = 'rounded-md border border-secondary px-2 py-1 text-xs hover:bg-hover-primary disabled:opacity-50'
function summary(r: Run) {
  try { const p = JSON.parse(r.result_json); if (typeof p.summary === 'string') return p.summary } catch { /* Runs stopped before a report have only a reason. */ }
  return r.ended_at ? r.error || r.stop_reason.replace(/_/g, ' ') : 'Working…'
}
export function GoalSummary({ r }: {r: Responsibility}) {
  return <><h3 className="font-medium">{r.title}</h3><p>{labels[r.status]} · {lastActiveLabel(r.updated_at)}</p>
    {!!r.progress.target && <><progress aria-label="Goal progress" max={r.progress.target} value={r.progress.done} /><p>{r.progress.done} / {r.progress.target} {r.progress.unit}</p></>}
    {r.next_action && <p>Next: {r.next_action}</p>}{r.next_run_at && <p>{nextFireLabel(r.next_run_at)}</p>}</>
}
function Detail({ agent, id, back, open }: { agent: string; id: string; back: () => void; open?: (id: string) => void }) {
  const { data, error } = useGoal(agent, id)
  const action = useGoalAction(agent)
  const first = data?.runs ?? []
  const cursor = first[first.length - 1]?.id ?? ''
  const history = useInfiniteQuery({
    queryKey: ['responsibilities', agent, id, 'older', cursor], initialPageParam: cursor, enabled: false,
    queryFn: async ({ pageParam }) => (await goals.Runs(id, pageParam)) ?? [],
    getNextPageParam: page => page.length === 20 ? page[page.length - 1].id : undefined,
  })
  return <section className="space-y-3 text-sm" aria-label="Responsibility details"><button className={button} onClick={back}>Back to goals</button>
    {error && <p role="alert">{String(error)}</p>}{data && <><GoalSummary r={data.responsibility} /><p>{data.responsibility.goal}</p><h4>Success criteria</h4><ul className="list-disc pl-4">{data.responsibility.success_criteria?.map(v => <li key={v}>{v}</li>)}</ul>
      {data.approval && <ResponsibilityApprovalCard agent={agent} goal={id} id={data.approval.id} />}
      <h4>Results</h4>{data.artifacts?.length ? data.artifacts.map(a => <button className="block underline" key={a.id} onClick={() => open?.(a.id)}>{a.title}</button>) : <p>No artifacts yet.</p>}
      <h4>Run history</h4><ol>{[...first, ...(history.data?.pages.flat() ?? [])].map(r => <li className="mb-2" key={r.id}><time>{new Date(r.started_at).toLocaleString()}</time><p>{summary(r)}</p></li>)}</ol>
      {first.length === 20 && (!history.data || history.hasNextPage) && <button className={button} disabled={history.isFetching} onClick={() => void history.fetchNextPage()}>Older runs</button>}
      {!['cancelled', 'completed'].includes(data.responsibility.status) && <button className={button} disabled={action.isPending} onClick={() => action.mutate(() => goals.Cancel(id, 'by you'))}>Cancel responsibility</button>}</>}
    {(action.error || history.error) && <p role="alert">{String(action.error || history.error)}</p>}</section>
}
export default function ResponsibilitiesPanel({ agent, open, initialID }: { agent: string; open?: (id: string) => void; initialID?: string }) {
  const { data, error, isLoading } = useGoals(agent)
  const action = useGoalAction(agent)
  const [selected, setSelected] = useState(initialID ?? '')
  if (selected) return <Detail agent={agent} id={selected} back={() => setSelected('')} open={open} />
  return <section aria-label="Responsibilities" className="space-y-2 text-sm">{isLoading && <p>Loading goals…</p>}{(error || action.error) && <p role="alert">{String(error || action.error)}</p>}
    {data?.length === 0 && <p>No responsibilities yet. Ask your agent to work toward a goal.</p>}
    {data?.map(r => <article className="space-y-1 rounded-lg border border-secondary p-2" key={r.id}><GoalSummary r={r} /><div className="flex gap-1">
      {r.status === 'draft' && <button className={button} disabled={action.isPending} onClick={() => action.mutate(() => goals.Accept(r.id))}>Accept</button>}
      {['active','waiting','waiting_approval'].includes(r.status) && <button className={button} disabled={action.isPending} onClick={() => action.mutate(() => goals.Pause(r.id))}>Pause</button>}
      {['paused','blocked'].includes(r.status) && <button className={button} disabled={action.isPending} onClick={() => action.mutate(() => goals.Resume(r.id))}>Resume</button>}
      <button className={button} onClick={() => setSelected(r.id)}>{r.status === 'completed' ? 'View result' : 'View details'}</button></div></article>)}
  </section>
}
