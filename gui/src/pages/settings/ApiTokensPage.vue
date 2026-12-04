<script setup lang="ts">
// ApiTokensPage.vue — Every user's API tokens, for admins (ADR 0027). Users
// create and revoke their own tokens on their profile; an admin can revoke any
// of them here, for instance when a program's host is compromised.
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import ApiTokenRevokeDialog from '@/components/users/ApiTokenRevokeDialog.vue'
import { Badge } from '@/components/ui/badge'
import AiAgentHint from '@/components/users/AiAgentHint.vue'
import { AlertCircle, KeyRound } from '@lucide/vue'
import { api, apiErrorMessage } from '@/services/api'
import { formatDate } from '@/lib/format'
import type { ApiResponse, ApiToken } from '@/types'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import EmptyState from '@/components/shared/EmptyState.vue'
import ResponsiveList from '@/components/shared/ResponsiveList.vue'
import type { ListColumn } from '@/components/shared/listColumns'

const { t } = useI18n()

// The token name leads, with its owner under it as on the users page, so the
// table fits the settings column from 1280 px up. Creation and last use give
// way first on narrower tables, and Revoke always stays in reach.
const columns = computed<ListColumn[]>(() => [
    { key: 'name', label: t('common.name'), mobile: 'title', class: 'min-w-40 whitespace-normal' },
    { key: 'hint', label: t('apiTokens.page.colToken') },
    { key: 'scope', label: t('apiTokens.colScope') },
    { key: 'created', label: t('apiTokens.colCreated'), from: 'lg', mobile: 'hidden', class: 'text-sm text-muted-foreground whitespace-nowrap' },
    { key: 'lastUsed', label: t('apiTokens.colLastUsed'), from: 'lg', mobileLabel: true, class: 'text-sm text-muted-foreground whitespace-nowrap' },
    { key: 'expires', label: t('apiTokens.colExpires'), class: 'text-sm whitespace-nowrap' },
])

const tokens = ref<ApiToken[]>([])
const loading = ref(true)
const loadError = ref<string | null>(null)
const revoking = ref<ApiToken | null>(null)

async function fetchTokens(): Promise<void> {
    loading.value = true
    loadError.value = null
    try {
        const res = await api<ApiResponse<ApiToken[]>>('/api/v1/api-tokens')
        tokens.value = res.data
    } catch (e: any) {
        loadError.value = apiErrorMessage(e, t('apiTokens.loadFailed'))
    } finally {
        loading.value = false
    }
}

onMounted(fetchTokens)

async function onRevoked(): Promise<void> {
    revoking.value = null
    await fetchTokens()
}

function isExpired(t: ApiToken): boolean {
    return t.expires_at !== null && new Date(t.expires_at).getTime() <= Date.now()
}
</script>

<template>
    <div class="flex flex-col gap-6">
        <div>
            <h2 class="text-lg font-semibold">{{ t('apiTokens.title') }}</h2>
            <p class="mt-1 text-sm text-muted-foreground">
                {{ t('apiTokens.page.description') }}
            </p>
        </div>

        <AiAgentHint />

        <Alert v-if="loadError" variant="destructive">
            <AlertCircle class="size-4" />
            <AlertDescription>{{ loadError }}</AlertDescription>
        </Alert>

        <ResponsiveList :items="tokens" :columns="columns" :loading="loading" :skeleton-rows="3"
            :label="t('apiTokens.title')">
            <template #name="{ item: token }">
                <span class="block text-sm font-medium">{{ token.name }}</span>
                <span class="mt-0.5 block text-xs font-normal text-muted-foreground wrap-anywhere" data-testid="api-token-owner">{{ token.user_email }}</span>
            </template>
            <template #hint="{ item: token }"><code class="text-xs">{{ token.hint }}…</code></template>
            <template #scope="{ item: token }">
                <Badge variant="outline" data-testid="api-token-scope">{{ t(`apiTokens.scope.${token.scope}`) }}</Badge>
            </template>
            <template #created="{ item: token }">
                <TimeAgo :value="token.created_at" />
            </template>
            <template #lastUsed="{ item: token }">
                <TimeAgo :value="token.last_used_at" :fallback="t('apiTokens.never')" />
            </template>
            <!-- Tokens expire at the end of the chosen day: the date is enough -->
            <template #expires="{ item: token, card }">
                <span :class="isExpired(token) ? 'text-destructive' : 'text-muted-foreground'">
                    <template v-if="!token.expires_at">{{ card ? t('apiTokens.noExpiry') : t('apiTokens.never') }}</template>
                    <template v-else-if="card">
                        {{ t(isExpired(token) ? 'apiTokens.expiredOn' : 'apiTokens.expiresOn', { date: formatDate(token.expires_at) }) }}
                    </template>
                    <template v-else>{{ (isExpired(token) ? t('apiTokens.expiredPrefix') : '') + formatDate(token.expires_at) }}</template>
                </span>
            </template>
            <template #actions="{ item: token }">
                <Button variant="outline" size="sm" @click="revoking = token">{{ t('apiTokens.revoke') }}</Button>
            </template>
            <template #empty>
                <EmptyState :icon="KeyRound" :title="t('apiTokens.page.empty')" />
            </template>
        </ResponsiveList>
    </div>

    <ApiTokenRevokeDialog :token="revoking" endpoint="/api/v1/api-tokens"
        @cancel="revoking = null" @revoked="onRevoked" />
</template>
