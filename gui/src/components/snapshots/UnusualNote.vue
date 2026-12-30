<script setup lang="ts">
/**
 * UnusualNote says why a snapshot looks very different from the usual ones of
 * its policy. Admins can compare it with the one before and mark it as
 * reviewed; once reviewed only a quiet line stays.
 */
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { TriangleAlert } from '@lucide/vue'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { formatDateTime } from '@/lib/format'
import { unusualReasons } from '@/lib/unusual'
import { api, apiErrorMessage } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import type { ApiResponse, Snapshot } from '@/types'

const props = defineProps<{ snapshot: Snapshot }>()
const emit = defineEmits<{ reviewed: [snapshot: Snapshot] }>()

const { t } = useI18n()
const auth = useAuthStore()
const reasons = computed(() => (props.snapshot.unusual ? unusualReasons(props.snapshot.unusual) : []))
const saving = ref(false)
const error = ref('')

async function accept() {
    saving.value = true
    error.value = ''
    try {
        const res = await api<ApiResponse<Snapshot>>(`/api/v1/snapshots/${props.snapshot.id}/unusual/accept`, { method: 'POST' })
        emit('reviewed', res.data)
    } catch (e) {
        error.value = apiErrorMessage(e, t('unusual.acceptFailed'))
    } finally {
        saving.value = false
    }
}
</script>

<template>
    <p v-if="snapshot.unusual?.accepted_at" class="text-sm text-muted-foreground" data-testid="unusual-reviewed">
        {{ t('unusual.reviewed', { what: reasons.join('; '), date: formatDateTime(snapshot.unusual.accepted_at) }) }}
    </p>
    <Alert v-else-if="snapshot.unusual" variant="warning" data-testid="unusual-note">
        <TriangleAlert aria-hidden="true" />
        <AlertTitle>{{ t('unusual.title') }}</AlertTitle>
        <AlertDescription>
            <ul class="list-disc pl-4">
                <li v-for="r in reasons" :key="r">{{ r }}</li>
            </ul>
            <p>{{ t('unusual.hint') }}</p>
            <div v-if="auth.isAdmin" class="mt-1 flex flex-wrap gap-2">
                <Button size="sm" variant="outline" as-child>
                    <RouterLink :to="{ name: 'snapshot-compare', params: { id: snapshot.id } }">{{ t('unusual.compare') }}</RouterLink>
                </Button>
                <Button size="sm" variant="ghost" :disabled="saving" @click="accept">{{ t('unusual.accept') }}</Button>
            </div>
            <p v-if="error" class="text-destructive" role="alert">{{ error }}</p>
        </AlertDescription>
    </Alert>
</template>
