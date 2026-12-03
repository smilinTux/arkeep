import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { ref } from 'vue'
import { mountPage } from '@/test/mount'
import { api } from '@/services/api'
import { useAddAgent } from '@/composables/useAddAgent'
import { SECRET_MASK } from '@/lib/agentInstall'
import AddAgentDialog from './AddAgentDialog.vue'

vi.mock('@/services/api', () => ({
    api: vi.fn(),
    apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))

const { live, copy } = vi.hoisted(() => ({
    live: {
        filter: null as null | ((c: { type: string; id: string }) => boolean),
        refresh: null as null | (() => unknown),
    },
    copy: vi.fn(),
}))
vi.mock('@/composables/useLiveRefresh', () => ({
    useLiveRefresh: (filter: (c: { type: string; id: string }) => boolean, refresh: () => unknown) => {
        live.filter = filter
        live.refresh = refresh
        return {}
    },
}))
vi.mock('@vueuse/core', async (importActual) => ({
    ...(await importActual<typeof import('@vueuse/core')>()),
    useClipboard: () => ({ copy, copied: ref(false) }),
}))

const SECRET = 'not-a-real-secret-0123'

function respond(url: string, opts?: { method?: string }) {
    if (url === '/api/v1/agents/install') {
        return Promise.resolve({ data: { server_version: 'v0.13.0', public_url: 'https://backup.example.com', grpc_host: '', grpc_port: '9090', grpc_tls: 'auto', enrollment: 'shared_secret' } })
    }
    if (url === '/api/v1/agents/install/credential' && opts?.method === 'POST') {
        return Promise.resolve({ data: { kind: 'shared_secret', value: SECRET, expires_at: null } })
    }
    if (url.startsWith('/api/v1/agents?')) return Promise.resolve({ data: { items: [{ id: 'a1', name: 'web-01' }], total: 1 } })
    if (url === '/api/v1/agents/a2') return Promise.resolve({ data: { id: 'a2', name: 'db-02', status: 'online' } })
    return Promise.reject(new Error(`unexpected ${url}`))
}

async function openDialog() {
    useAddAgent().openAddAgent()
    const mounted = await mountPage(AddAgentDialog, { attachTo: document.body })
    await flushPromises()
    return mounted
}

const credentialCalls = () => vi.mocked(api).mock.calls.filter(([url]) => url === '/api/v1/agents/install/credential')
const text = () => document.body.textContent ?? ''

describe('AddAgentDialog', () => {
    beforeEach(() => {
        vi.mocked(api).mockReset().mockImplementation(respond as never)
        copy.mockReset()
    })
    afterEach(() => {
        useAddAgent().addAgentOpen.value = false
        document.body.innerHTML = ''
    })

    it('fills the commands with the server addresses and keeps the secret masked', async () => {
        await openDialog()
        const server = document.querySelector<HTMLInputElement>('#add-agent-server')!
        expect(server.value).toBe('backup.example.com:9090')
        expect(document.querySelector<HTMLInputElement>('#add-agent-http')!.value).toBe('https://backup.example.com')
        expect(text()).toContain('https://pkg.arkeep.io/apt stable main')
        expect(text()).toContain(`ARKEEP_AGENT_SECRET=${SECRET_MASK}`)
        expect(text()).not.toContain(SECRET)
        expect(credentialCalls()).toHaveLength(0)
    })

    it('reveals the secret on request, in the field and the commands', async () => {
        await openDialog()
        document.querySelector<HTMLButtonElement>('[data-testid="add-agent-reveal"]')!.click()
        await flushPromises()
        expect(credentialCalls()).toHaveLength(1)
        expect(document.querySelector('[data-testid="add-agent-secret"]')!.textContent!.trim()).toBe(SECRET)
        expect(text()).toContain(`ARKEEP_AGENT_SECRET=${SECRET}`)

        document.querySelector<HTMLButtonElement>('[data-testid="add-agent-reveal"]')!.click()
        await flushPromises()
        expect(text()).not.toContain(SECRET)
    })

    it('copies a command with the real secret while it stays masked', async () => {
        await openDialog()
        document.querySelector<HTMLButtonElement>('[data-testid="install-copy-debian-configure"]')!.click()
        await flushPromises()
        expect(copy).toHaveBeenCalledTimes(1)
        expect(copy.mock.calls[0]![0]).toContain(`ARKEEP_AGENT_SECRET=${SECRET}`)
        expect(text()).not.toContain(SECRET)
    })

    it('copies a command without the secret without reading it', async () => {
        await openDialog()
        document.querySelector<HTMLButtonElement>('[data-testid="install-copy-debian-repository"]')!.click()
        await flushPromises()
        expect(copy.mock.calls[0]![0]).toContain('apt-get install -y arkeep-agent')
        expect(credentialCalls()).toHaveLength(0)
    })

    it('follows the system and architecture chosen', async () => {
        await openDialog()
        document.querySelector<HTMLButtonElement>('[data-testid="add-agent-system-docker"]')!.click()
        await flushPromises()
        expect(text()).toContain('arkeepio/arkeep-agent:v0.13.0')
        expect(document.querySelector('[data-testid="add-agent-arch-amd64"]')).toBeNull()

        document.querySelector<HTMLButtonElement>('[data-testid="add-agent-system-macos"]')!.click()
        await flushPromises()
        expect(text()).toContain('arkeep-agent_darwin_arm64.tar.gz')
        document.querySelector<HTMLButtonElement>('[data-testid="add-agent-arch-amd64"]')!.click()
        await flushPromises()
        expect(text()).toContain('arkeep-agent_darwin_amd64.tar.gz')
    })

    it('says when the new agent connects, and opens it', async () => {
        const { router } = await openDialog()
        expect(text()).toContain('Waiting for a new agent to connect')
        // A known agent changing is not the new one.
        expect(live.filter!({ type: 'agents', id: 'a1' })).toBe(false)
        expect(live.filter!({ type: 'agents', id: 'a2' })).toBe(true)
        await live.refresh!()
        await flushPromises()
        expect(text()).toContain('db-02 is connected')

        document.querySelector<HTMLButtonElement>('[data-testid="add-agent-open"]')!.click()
        await flushPromises()
        expect(router.push).toHaveBeenCalledWith('/agents/a2')
        expect(useAddAgent().addAgentOpen.value).toBe(false)
    })
})
