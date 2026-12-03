import { ref } from 'vue'

/**
 * Whether the "Add agent" dialog is open. One dialog, mounted in the app
 * layout, opened from the Agents page, the getting-started checklist and the
 * command palette.
 */
const addAgentOpen = ref(false)

export function useAddAgent() {
    return {
        addAgentOpen,
        openAddAgent: () => {
            addAgentOpen.value = true
        },
    }
}
