import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { Events } from '@wailsio/runtime'
import { proactive } from './api'

export function subscribeProactive(qc: QueryClient) {
  const changed = () => { void qc.invalidateQueries({ queryKey: ['proactive'] }) }
  const proposed = Events.On('proactive:proposed', changed)
  const resolved = Events.On('proactive:resolved', changed)
  return () => { proposed(); resolved() }
}

// Status is an argument rather than a constant so the UI can ask for the full
// history later. The default view is the undecided queue.
export function useProactive(agentID: string, status = 'pending') {
  return useQuery({
    queryKey: ['proactive', agentID, status],
    enabled: !!agentID,
    queryFn: async () => {
      const res = await proactive.List(agentID, status)
      if (res.error) throw new Error(res.error.message)
      return res.actions ?? []
    },
  })
}

export function useApproveProactive() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (id: string) => {
      const res = await proactive.ApproveAction(id)
      if (res.error) throw new Error(res.error.message)
    },
    onSettled: () => { void qc.invalidateQueries({ queryKey: ['proactive'] }) },
  })
}

export function useDismissProactive() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (id: string) => {
      const res = await proactive.DismissAction(id)
      if (res.error) throw new Error(res.error.message)
    },
    onSettled: () => { void qc.invalidateQueries({ queryKey: ['proactive'] }) },
  })
}

export function useUndoProactive() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (id: string) => {
      const res = await proactive.UndoAction(id)
      if (res.error) throw new Error(res.error.message)
    },
    onSettled: () => { void qc.invalidateQueries({ queryKey: ['proactive'] }) },
  })
}
