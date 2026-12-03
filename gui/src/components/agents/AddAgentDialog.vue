<script setup lang="ts">
/**
 * "Add agent" (admins): the commands that install and start the agent on a
 * new machine, per system, filled in with this server's addresses and the
 * agent's credential, then a live wait for the new agent to connect.
 *
 * The credential is the shared agent secret today. It is fetched only when
 * the admin reveals or copies it (each read is audited), and shown masked
 * until revealed. One-time enrollment tokens would come from the same
 * endpoint, with another kind; the dialog only labels it differently.
 */
import { computed, ref, watch, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useClipboard } from '@vueuse/core'
import {
    Check,
    Container,
    Copy,
    ExternalLink,
    Eye,
    EyeOff,
    Laptop,
    LoaderCircle,
    Monitor,
    Package,
    PackageOpen,
    PartyPopper,
    Terminal,
} from '@lucide/vue'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import InstallCommand from '@/components/agents/InstallCommand.vue'
import { useAddAgent } from '@/composables/useAddAgent'
import { useLiveRefresh } from '@/composables/useLiveRefresh'
import {
    ARCHES,
    DOCS_URL,
    INSTALL_SYSTEMS,
    SECRET_PLACEHOLDER,
    defaultAddresses,
    envFile,
    installSteps,
    maskSecret,
    type Arch,
    type EnrollmentCredential,
    type InstallInfo,
    type InstallSystem,
} from '@/lib/agentInstall'
import { cn } from '@/lib/utils'
import { api, apiErrorMessage } from '@/services/api'
import type { Agent, ApiResponse, PaginatedResponse } from '@/types'

const { t } = useI18n()
const router = useRouter()
const { addAgentOpen } = useAddAgent()

const SYSTEM_ICONS: Record<InstallSystem, Component> = {
    debian: Package,
    rhel: PackageOpen,
    linux: Terminal,
    docker: Container,
    windows: Monitor,
    macos: Laptop,
}

// ---------------------------------------------------------------------------
// What the server says about itself
// ---------------------------------------------------------------------------

const info = ref<InstallInfo | null>(null)
const loadError = ref('')
const serverAddr = ref('')
const httpAddr = ref('')

async function loadInfo() {
    loadError.value = ''
    try {
        const res = await api<ApiResponse<InstallInfo>>('/api/v1/agents/install')
        info.value = res.data
        const addr = defaultAddresses(res.data, window.location)
        serverAddr.value = addr.serverAddr
        httpAddr.value = addr.httpAddr
    } catch (e) {
        loadError.value = apiErrorMessage(e, t('addAgent.loadFailed'))
    }
}

// ---------------------------------------------------------------------------
// The credential: fetched on reveal or copy, never before
// ---------------------------------------------------------------------------

const credential = ref<EnrollmentCredential | null>(null)
const revealed = ref(false)
const credentialBusy = ref(false)
const credentialError = ref('')

async function fetchCredential(): Promise<string | null> {
    if (credential.value) return credential.value.value
    credentialBusy.value = true
    credentialError.value = ''
    try {
        const res = await api<ApiResponse<EnrollmentCredential>>('/api/v1/agents/install/credential', { method: 'POST' })
        credential.value = res.data
        return res.data.value
    } catch (e) {
        credentialError.value = apiErrorMessage(e, t('addAgent.secretFailed'))
        return null
    } finally {
        credentialBusy.value = false
    }
}

async function toggleReveal() {
    if (revealed.value) {
        revealed.value = false
        return
    }
    if (await fetchCredential()) revealed.value = true
}

// legacy: copying also works on a server reached over plain HTTP, where the
// browser offers no clipboard API.
const { copy, copied } = useClipboard({ legacy: true, copiedDuring: 1800 })
const copiedId = ref('')

/** Copies text, with the real secret in place of the placeholder. */
async function copyWithSecret(id: string, text: string) {
    let full = text
    if (text.includes(SECRET_PLACEHOLDER)) {
        const secret = await fetchCredential()
        if (!secret) return
        full = text.replaceAll(SECRET_PLACEHOLDER, secret)
    }
    await copy(full)
    copiedId.value = id
}

// ---------------------------------------------------------------------------
// Commands
// ---------------------------------------------------------------------------

const system = ref<InstallSystem>('debian')
const arch = ref<Arch>('amd64')

// The architecture carries over between Linux systems; macOS starts on
// Apple silicon, its most common one.
watch(system, (s) => {
    const arches = ARCHES[s]
    if (arches.length > 0 && (s === 'macos' || !arches.includes(arch.value))) arch.value = arches[0]!
})

const settings = computed(() => ({
    serverAddr: serverAddr.value.trim(),
    httpAddr: httpAddr.value.trim().replace(/\/+$/, ''),
    tls: info.value?.grpc_tls ?? 'auto',
    secret: SECRET_PLACEHOLDER,
    serverVersion: info.value?.server_version ?? '',
    arch: arch.value,
}))

const steps = computed(() => installSteps(system.value, settings.value))
const env = computed(() => envFile(settings.value))
const usesEnvFile = computed(() => ['debian', 'rhel', 'linux'].includes(system.value))

function archLabel(a: Arch): string {
    return t(`addAgent.arches.${system.value === 'macos' ? `mac_${a}` : a}`)
}

/** Text as shown: the secret itself once revealed, dots before. */
function shown(text: string): string {
    return revealed.value && credential.value ? text.replaceAll(SECRET_PLACEHOLDER, credential.value.value) : maskSecret(text)
}

// ---------------------------------------------------------------------------
// Waiting for the new agent
// ---------------------------------------------------------------------------

// Agents known when the dialog opened; an agent outside them is the new one.
const known = ref<Set<string> | null>(null)
const candidates = new Set<string>()
const connected = ref<Agent | null>(null)

async function loadKnown() {
    try {
        const res = await api<ApiResponse<PaginatedResponse<Agent>>>('/api/v1/agents?limit=100')
        known.value = new Set(res.data.items.map((a) => a.id))
    } catch {
        known.value = new Set()
    }
}

useLiveRefresh(
    (c) => {
        if (c.type !== 'agents' || !addAgentOpen.value || connected.value || !known.value) return false
        if (c.id === '' || known.value.has(c.id)) return false
        candidates.add(c.id)
        return true
    },
    async () => {
        for (const id of [...candidates]) {
            candidates.delete(id)
            try {
                const res = await api<ApiResponse<Agent>>(`/api/v1/agents/${id}`)
                if (res.data.status === 'online') {
                    connected.value = res.data
                    return
                }
                // Registered but not online yet: the next change says when.
            } catch {
                // Gone again, or not readable: keep waiting.
            }
        }
    },
)

watch(addAgentOpen, (open) => {
    if (!open) return
    connected.value = null
    revealed.value = false
    credentialError.value = ''
    candidates.clear()
    known.value = null
    void loadKnown()
    if (!info.value) void loadInfo()
}, { immediate: true })

function openAgent() {
    if (!connected.value) return
    const id = connected.value.id
    addAgentOpen.value = false
    router.push(`/agents/${id}`)
}
</script>

<template>
    <Dialog v-model:open="addAgentOpen">
        <DialogContent
            class="flex max-h-[calc(100dvh-1.5rem)] flex-col gap-0 overflow-clip p-0 sm:max-w-2xl"
            data-testid="add-agent-dialog">
            <DialogHeader class="border-b px-5 pt-5 pr-12 pb-4 text-left sm:px-6">
                <DialogTitle class="text-lg">{{ t('addAgent.title') }}</DialogTitle>
                <DialogDescription>{{ t('addAgent.description') }}</DialogDescription>
            </DialogHeader>

            <div class="flex-1 space-y-6 overflow-y-auto overscroll-contain px-5 py-5 sm:px-6">
                <p v-if="loadError" role="alert" class="text-sm text-destructive">{{ loadError }}</p>

                <!-- 1. System -->
                <section aria-labelledby="add-agent-system" class="space-y-3">
                    <h3 id="add-agent-system" class="flex items-center gap-2 text-sm font-medium">
                        <span class="flex size-5 items-center justify-center rounded-full bg-primary/10 text-[11px] font-semibold text-primary-text">1</span>
                        {{ t('addAgent.chooseSystem') }}
                    </h3>
                    <div role="radiogroup" :aria-label="t('addAgent.chooseSystem')"
                        class="grid grid-cols-3 gap-2 sm:grid-cols-6">
                        <button v-for="s in INSTALL_SYSTEMS" :key="s" type="button" role="radio"
                            :aria-checked="system === s" :data-testid="`add-agent-system-${s}`"
                            :class="cn('flex flex-col items-center gap-1.5 rounded-lg border px-2 py-2.5 text-xs font-medium transition-[color,background-color,border-color,box-shadow] duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                                system === s
                                    ? 'border-primary/50 bg-primary/[0.06] text-foreground shadow-xs ring-1 ring-primary/20 dark:bg-primary/[0.12]'
                                    : 'text-muted-foreground hover:border-foreground/20 hover:bg-accent/50 hover:text-foreground')"
                            @click="system = s">
                            <component :is="SYSTEM_ICONS[s]" class="size-5" aria-hidden="true" />
                            <span class="text-center leading-tight">{{ t(`addAgent.systems.${s}`) }}</span>
                        </button>
                    </div>
                </section>

                <!-- Connection -->
                <section aria-labelledby="add-agent-connection" class="space-y-3 rounded-lg border bg-muted/30 p-3.5 sm:p-4">
                    <h3 id="add-agent-connection" class="text-sm font-medium">{{ t('addAgent.connection') }}</h3>
                    <div class="grid gap-3 sm:grid-cols-2">
                        <div class="space-y-1.5">
                            <Label for="add-agent-server" class="text-xs">{{ t('addAgent.serverAddr') }}</Label>
                            <Input id="add-agent-server" v-model="serverAddr" class="h-8 font-mono text-xs" spellcheck="false"
                                autocomplete="off" />
                        </div>
                        <div v-if="info?.grpc_tls !== 'certificate' && info?.grpc_tls !== 'insecure'" class="space-y-1.5">
                            <Label for="add-agent-http" class="text-xs">{{ t('addAgent.httpAddr') }}</Label>
                            <Input id="add-agent-http" v-model="httpAddr" class="h-8 font-mono text-xs" spellcheck="false"
                                autocomplete="off" />
                        </div>
                    </div>
                    <p class="text-xs text-muted-foreground">{{ t('addAgent.addressHint') }}</p>

                    <!-- The credential -->
                    <div class="space-y-1.5">
                        <span id="add-agent-secret-label" class="text-xs font-medium">{{ t('addAgent.secret') }}</span>
                        <div class="flex items-center gap-1.5">
                            <code aria-labelledby="add-agent-secret-label" data-testid="add-agent-secret"
                                class="flex h-8 min-w-0 flex-1 items-center truncate rounded-md border bg-background px-2.5 font-mono text-xs">
                                {{ revealed && credential ? credential.value : maskSecret(SECRET_PLACEHOLDER) }}
                            </code>
                            <Button variant="outline" size="icon" class="size-8 shrink-0" :disabled="credentialBusy"
                                :aria-label="revealed ? t('addAgent.hideSecret') : t('addAgent.revealSecret')"
                                :title="revealed ? t('addAgent.hideSecret') : t('addAgent.revealSecret')"
                                data-testid="add-agent-reveal" @click="toggleReveal">
                                <LoaderCircle v-if="credentialBusy" class="size-4 motion-safe:animate-spin" aria-hidden="true" />
                                <component :is="revealed ? EyeOff : Eye" v-else class="size-4" aria-hidden="true" />
                            </Button>
                            <Button variant="outline" size="icon" class="size-8 shrink-0" :disabled="credentialBusy"
                                :aria-label="t('addAgent.copySecret')" :title="t('addAgent.copySecret')"
                                data-testid="add-agent-copy-secret" @click="copyWithSecret('secret', SECRET_PLACEHOLDER)">
                                <component :is="copied && copiedId === 'secret' ? Check : Copy" class="size-4" aria-hidden="true" />
                            </Button>
                        </div>
                        <p class="text-xs text-muted-foreground">{{ t('addAgent.secretHint') }}</p>
                        <p v-if="credentialError" role="alert" class="text-xs text-destructive">{{ credentialError }}</p>
                    </div>
                </section>

                <!-- 2. Commands -->
                <section aria-labelledby="add-agent-run" class="space-y-3">
                    <div class="flex flex-wrap items-center justify-between gap-2">
                        <h3 id="add-agent-run" class="flex items-center gap-2 text-sm font-medium">
                            <span class="flex size-5 items-center justify-center rounded-full bg-primary/10 text-[11px] font-semibold text-primary-text">2</span>
                            {{ t('addAgent.runOnMachine') }}
                        </h3>
                        <div v-if="ARCHES[system].length > 0" role="radiogroup" :aria-label="t('addAgent.arch')"
                            class="inline-flex rounded-lg bg-muted p-0.5 text-xs">
                            <button v-for="a in ARCHES[system]" :key="a" type="button" role="radio" :aria-checked="arch === a"
                                :data-testid="`add-agent-arch-${a}`"
                                class="rounded-md px-2.5 py-1 font-medium text-muted-foreground transition-colors aria-checked:bg-background aria-checked:text-foreground aria-checked:shadow-xs focus-visible:outline-2 focus-visible:outline-ring"
                                @click="arch = a">
                                {{ archLabel(a) }}
                            </button>
                        </div>
                    </div>

                    <div class="space-y-3">
                        <InstallCommand v-for="step in steps" :key="`${system}-${step.id}`" :id="`${system}-${step.id}`"
                            :title="t(`addAgent.steps.${step.id}`)" :code="shown(step.code)" :shell="step.shell"
                            :copied="copied && copiedId === `${system}-${step.id}`"
                            :alternative="step.id === 'package'"
                            @copy="copyWithSecret(`${system}-${step.id}`, step.code)" />
                        <InstallCommand v-if="usesEnvFile" id="env-file" :title="t('addAgent.steps.envFile')"
                            :code="shown(env)" shell="env" :copied="copied && copiedId === 'env-file'" collapsible
                            @copy="copyWithSecret('env-file', env)" />
                    </div>
                </section>

                <!-- 3. Waiting -->
                <section aria-labelledby="add-agent-wait" class="space-y-3">
                    <h3 id="add-agent-wait" class="flex items-center gap-2 text-sm font-medium">
                        <span class="flex size-5 items-center justify-center rounded-full bg-primary/10 text-[11px] font-semibold text-primary-text">3</span>
                        {{ t('addAgent.waitTitle') }}
                    </h3>
                    <div aria-live="polite" data-testid="add-agent-status"
                        :class="cn('flex items-center gap-3 rounded-lg border px-3.5 py-3 transition-colors duration-300',
                            connected ? 'border-status-healthy/40 bg-status-healthy-soft' : 'border-dashed')">
                        <template v-if="connected">
                            <span class="flex size-8 shrink-0 items-center justify-center rounded-full bg-status-healthy-solid text-white motion-safe:animate-in motion-safe:zoom-in-50">
                                <PartyPopper class="size-4" aria-hidden="true" />
                            </span>
                            <div class="min-w-0 flex-1">
                                <p class="truncate text-sm font-medium">{{ t('addAgent.connected', { name: connected.name }) }}</p>
                                <p class="text-xs text-muted-foreground">{{ t('addAgent.connectedHint') }}</p>
                            </div>
                            <Button size="sm" class="shrink-0" data-testid="add-agent-open" @click="openAgent">
                                {{ t('addAgent.openAgent') }}
                            </Button>
                        </template>
                        <template v-else>
                            <span class="relative flex size-2.5 shrink-0" aria-hidden="true">
                                <span class="absolute inline-flex size-full rounded-full bg-status-running opacity-60 motion-safe:animate-ping" />
                                <span class="relative inline-flex size-2.5 rounded-full bg-status-running" />
                            </span>
                            <p class="text-sm text-muted-foreground">{{ t('addAgent.waiting') }}</p>
                        </template>
                    </div>
                </section>
            </div>

            <div class="flex flex-col-reverse gap-2 border-t bg-muted/30 px-5 py-3 sm:flex-row sm:items-center sm:justify-between sm:px-6">
                <a :href="DOCS_URL" target="_blank" rel="noopener noreferrer"
                    class="inline-flex items-center justify-center gap-1.5 rounded-sm text-xs font-medium text-muted-foreground hover:text-foreground hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
                    {{ t('addAgent.docs') }}
                    <ExternalLink class="size-3.5" aria-hidden="true" />
                    <span class="sr-only">{{ t('addAgent.opensInNewTab') }}</span>
                </a>
                <Button :variant="connected ? 'default' : 'outline'" size="sm" data-testid="add-agent-done"
                    @click="addAgentOpen = false">
                    {{ t('addAgent.done') }}
                </Button>
            </div>
        </DialogContent>
    </Dialog>
</template>
