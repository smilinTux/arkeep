<script setup lang="ts">
/**
 * The Settings tab of a destination: where and how it stores the repository,
 * maintenance mode and repairs (admins), and the actions that cannot be undone
 * lightly, set apart at the bottom.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { DatabaseBackup, PencilLine, Trash2 } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import SectionCard from '@/components/shared/SectionCard.vue'
import FactItem from '@/components/shared/FactItem.vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import DestinationRepairSection from '@/components/destinations/DestinationRepairSection.vue'
import { useAuthStore } from '@/stores/auth'
import { destinationLocation, destinationRegion } from '@/lib/destinationLocation'
import { EMPTY_VALUE } from '@/lib/format'
import type { Destination } from '@/types'

const props = defineProps<{ destination: Destination; typeLabel: string }>()
const emit = defineEmits<{ edit: []; resetRepository: []; delete: []; changed: [] }>()

const { t } = useI18n()
const authStore = useAuthStore()

const location = computed(() => destinationLocation(props.destination))
const region = computed(() => destinationRegion(props.destination))
</script>

<template>
    <div class="flex flex-col gap-6">
        <SectionCard :title="t('destinationTabs.settings.configuration')">
            <template v-if="authStore.isAdmin" #actions>
                <Button variant="outline" size="sm" data-testid="settings-edit" @click="emit('edit')">
                    <PencilLine class="w-4 h-4 mr-1.5" />
                    {{ t('common.edit') }}
                </Button>
            </template>
            <dl class="grid grid-cols-1 gap-x-6 gap-y-5 sm:grid-cols-2 lg:grid-cols-3">
                <FactItem :label="t('destinationTabs.settings.type')" :value="typeLabel" />
                <FactItem :label="t('destinationTabs.settings.location')" :value="location || EMPTY_VALUE" :mono="!!location"
                    class="sm:col-span-2" />
                <FactItem v-if="region" :label="t('destinationTabs.settings.region')" :value="region" mono />
                <FactItem :label="t('destinationTabs.settings.state')">
                    <StatusBadge :status="destination.enabled ? 'healthy' : 'idle'"
                        :label="destination.enabled ? t('common.enabled') : t('common.disabled')" />
                </FactItem>
                <FactItem :label="t('destinations.appendOnly')"
                    :value="destination.append_only ? t('destinationTabs.settings.appendOnlyYes') : t('destinationTabs.settings.appendOnlyNo')" />
                <FactItem :label="t('destinationTabs.settings.repository')">
                    <TimeAgo v-if="destination.repo_initialized_at" :value="destination.repo_initialized_at" mode="absolute" />
                    <span v-else class="font-normal text-muted-foreground">{{ t('destinationTabs.settings.repositoryNotYet') }}</span>
                </FactItem>
                <FactItem :label="t('destinationTabs.settings.repositoryPassword')"
                    :value="destination.has_repo_password ? t('destinationTabs.settings.passwordOnFile') : t('destinationTabs.settings.passwordFromPolicies')" />
                <FactItem :label="t('destinationTabs.settings.maintenanceAgent')" :value="destination.retention_agent_name || EMPTY_VALUE" />
                <FactItem :label="t('destinationDetail.created')">
                    <TimeAgo :value="destination.created_at" mode="absolute" />
                </FactItem>
                <FactItem :label="t('destinationTabs.settings.updated')">
                    <TimeAgo :value="destination.updated_at" mode="absolute" />
                </FactItem>
            </dl>
        </SectionCard>

        <DestinationRepairSection v-if="authStore.isAdmin" :destination="destination" @changed="emit('changed')" />

        <SectionCard v-if="authStore.isAdmin" :title="t('destinationTabs.settings.dangerZone')"
            class="border-destructive/40" body-class="gap-0 divide-y py-0" data-testid="danger-zone">
            <div v-if="destination.repo_initialized_at" class="flex flex-col gap-3 py-4 sm:flex-row sm:items-center sm:justify-between">
                <div class="min-w-0">
                    <p class="text-sm font-medium">{{ t('destinationTabs.settings.newRepositoryTitle') }}</p>
                    <p class="mt-0.5 text-sm text-muted-foreground">{{ t('destinationTabs.settings.newRepositoryHelp') }}</p>
                </div>
                <Button variant="outline" size="sm" class="shrink-0 self-start sm:self-auto" data-testid="settings-reset-repository"
                    @click="emit('resetRepository')">
                    <DatabaseBackup class="w-4 h-4 mr-1.5" />
                    {{ t('destinationDetail.newRepository') }}
                </Button>
            </div>
            <div class="flex flex-col gap-3 py-4 sm:flex-row sm:items-center sm:justify-between">
                <div class="min-w-0">
                    <p class="text-sm font-medium">{{ t('destinationTabs.settings.deleteTitle') }}</p>
                    <p class="mt-0.5 text-sm text-muted-foreground">{{ t('destinationTabs.settings.deleteHelp') }}</p>
                </div>
                <Button variant="outline" size="sm" data-testid="settings-delete"
                    class="shrink-0 self-start border-destructive/40 text-destructive hover:bg-destructive/5 hover:text-destructive sm:self-auto"
                    @click="emit('delete')">
                    <Trash2 class="w-4 h-4 mr-1.5" />
                    {{ t('common.delete') }}
                </Button>
            </div>
        </SectionCard>
    </div>
</template>
