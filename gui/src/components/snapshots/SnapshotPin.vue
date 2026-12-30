<script setup lang="ts">
/**
 * SnapshotPin shows who pinned a snapshot, when and why. Admins can pin it with
 * a note, change the note and unpin it. Retention never forgets a pinned one.
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Pin } from '@lucide/vue'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Field, FieldLabel } from '@/components/ui/field'
import { formatDateTime } from '@/lib/format'
import { api, apiErrorMessage } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import type { ApiResponse, Snapshot } from '@/types'

const props = defineProps<{ snapshot: Snapshot }>()
const emit = defineEmits<{ changed: [snapshot: Snapshot] }>()

const { t } = useI18n()
const auth = useAuthStore()
const editing = ref(false)
const note = ref('')
const saving = ref(false)
const error = ref('')

watch(() => props.snapshot.id, () => {
    editing.value = false
    error.value = ''
})

function edit() {
    note.value = props.snapshot.pin?.note ?? ''
    error.value = ''
    editing.value = true
}

async function save(options: { method: 'PUT'; body: { note: string } } | { method: 'DELETE' }) {
    saving.value = true
    error.value = ''
    try {
        const res = await api<ApiResponse<Snapshot>>(`/api/v1/snapshots/${props.snapshot.id}/pin`, options)
        editing.value = false
        emit('changed', res.data)
    } catch (e) {
        error.value = apiErrorMessage(e, t('pin.saveFailed'))
    } finally {
        saving.value = false
    }
}
</script>

<template>
    <div v-if="snapshot.pin || (auth.isAdmin && !snapshot.destination_deleted)" class="flex flex-col gap-3" data-testid="snapshot-pin">
        <Alert v-if="snapshot.pin">
            <Pin aria-hidden="true" />
            <AlertTitle>{{ t('pin.title') }}</AlertTitle>
            <AlertDescription>
                <p v-if="snapshot.pin.note" class="break-words text-foreground">{{ snapshot.pin.note }}</p>
                <p>{{ t('pin.by', { name: snapshot.pin.by, date: formatDateTime(snapshot.pin.at) }) }}</p>
                <div v-if="auth.isAdmin && !editing" class="mt-1 flex flex-wrap gap-2">
                    <Button size="sm" variant="outline" :disabled="saving" @click="edit">{{ t('pin.editNote') }}</Button>
                    <Button size="sm" variant="ghost" :disabled="saving" data-testid="unpin" @click="save({ method: 'DELETE' })">{{ t('pin.unpin') }}</Button>
                </div>
            </AlertDescription>
        </Alert>
        <Button v-else-if="!editing" size="sm" variant="outline" class="self-start" @click="edit">
            <Pin aria-hidden="true" />
            {{ t('pin.pin') }}
        </Button>

        <form v-if="editing" class="flex flex-col gap-2" @submit.prevent="save({ method: 'PUT', body: { note } })">
            <p v-if="!snapshot.pin" class="text-sm text-muted-foreground">{{ t('pin.help') }}</p>
            <Field>
                <FieldLabel for="pin-note">{{ t('pin.note') }}</FieldLabel>
                <Input id="pin-note" v-model="note" maxlength="500" :placeholder="t('pin.notePlaceholder')" />
            </Field>
            <div class="flex gap-2">
                <Button size="sm" type="submit" :disabled="saving">{{ snapshot.pin ? t('pin.save') : t('pin.pin') }}</Button>
                <Button size="sm" type="button" variant="ghost" :disabled="saving" @click="editing = false">{{ t('common.cancel') }}</Button>
            </div>
        </form>
        <p v-if="error" class="text-sm text-destructive" role="alert">{{ error }}</p>
    </div>
</template>
