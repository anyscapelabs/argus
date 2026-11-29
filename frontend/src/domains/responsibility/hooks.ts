import { Events } from '@wailsio/runtime'
import { useQuery, useQueryClient, useMutation, type QueryClient } from '@tanstack/react-query'
import { enabled, goals, flag } from './api'
import { savePreference } from '../preferences/api'

const flagKey = ['preferences', flag]

// Chat, the panel, and historical approval cards share these queries. Listen
// once per window so opening the panel doesn't issue a second set of refetches.
export function subscribeGoalEvents(qc: QueryClient) {
  const setting = Events.On('responsibility:setting', e => qc.setQueryData(flagKey, e.data === true))
  const updated = Events.On('responsibility:updated', e => {
    const agent = e.data?.agent_id
    if (agent) void qc.invalidateQueries({ queryKey: ['responsibilities', agent] })
  })
  return () => { setting(); updated() }
}

export function useGoalFlag() {
  return useQuery({ queryKey: flagKey, queryFn: enabled, staleTime: Infinity })
}
export function useSetGoalFlag() {
  const qc = useQueryClient()
  return useMutation({ mutationFn: (value: boolean) => savePreference(flag, String(value)), onSuccess: (_, value) => qc.setQueryData(flagKey, value) })
}
export function useGoals(agent: string, active = true) {
  return useQuery({ queryKey: ['responsibilities', agent, 'list'], enabled: active, queryFn: async () => (await goals.List(agent, 'all')) ?? [] })
}
export function useGoal(agent: string, id: string) {
  return useQuery({ queryKey: ['responsibilities', agent, id, 'detail'], queryFn: () => goals.Get(id) })
}
export function useApproval(agent: string, goal: string, id: string) {
  return useQuery({ queryKey: ['responsibilities', agent, goal, 'approval', id], queryFn: () => goals.Approval(id) })
}
export function useGoalAction(agent: string) {
  const qc = useQueryClient()
  return useMutation({ mutationFn: (action: () => PromiseLike<void>) => Promise.resolve(action()), onSettled: () => qc.invalidateQueries({ queryKey: ['responsibilities', agent] }) })
}
