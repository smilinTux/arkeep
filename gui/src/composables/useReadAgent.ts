/**
 * useReadAgent picks the agent that reads a snapshot's repository for the
 * browser and the compare page: the snapshot's own agent when it is online,
 * otherwise the first online agent (an imported snapshot has no agent of its
 * own). Any agent that can reach the repository works, and the user can pick
 * another.
 */
import { ref } from 'vue'
import { api } from '@/services/api'
import type { Agent, ApiResponse, PaginatedResponse, Snapshot } from '@/types'

export function useReadAgent() {
  const agentId = ref('')
  const agentName = ref('')
  // offlineAgentName names the snapshot's own agent when it is offline.
  const offlineAgentName = ref('')
  const noAgentOnline = ref(false)

  function reset() {
    agentId.value = ''
    agentName.value = ''
    offlineAgentName.value = ''
    noAgentOnline.value = false
  }

  async function pick(s: Snapshot) {
    if (s.agent_id) {
      try {
        const res = await api<ApiResponse<Agent>>(`/api/v1/agents/${s.agent_id}`)
        if (res.data.status === 'online') {
          agentId.value = res.data.id
          agentName.value = res.data.name
          return
        }
        offlineAgentName.value = res.data.name
      } catch {
        offlineAgentName.value = s.agent_name
      }
    }
    try {
      const res = await api<ApiResponse<PaginatedResponse<Agent>>>('/api/v1/agents?status=online&limit=1')
      const first = res.data.items?.[0]
      if (first) {
        agentId.value = first.id
        agentName.value = first.name
        return
      }
    } catch {
      // Fall through: the user can still pick an agent by hand.
    }
    noAgentOnline.value = true
  }

  // chosen records an agent picked by hand.
  function chosen(item: Record<string, unknown> | null) {
    agentName.value = (item?.name as string | undefined) ?? ''
    noAgentOnline.value = false
    offlineAgentName.value = ''
  }

  return { agentId, agentName, offlineAgentName, noAgentOnline, pick, reset, chosen }
}
