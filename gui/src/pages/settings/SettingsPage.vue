<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Bell, DatabaseBackup, Hourglass, KeyRound, KeySquare, Mail, RefreshCcw, ScrollText } from '@lucide/vue'
import { useI18n } from 'vue-i18n'
import PageHeader from '@/components/shared/PageHeader.vue'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const sections = computed(() => [
    { name: 'settings-oidc', label: t('nav.openidConnect'), icon: KeyRound },
    { name: 'settings-smtp', label: t('nav.smtp'), icon: Mail },
    { name: 'settings-notifications', label: t('nav.notifications'), icon: Bell },
    { name: 'settings-logs', label: t('nav.logRetention'), icon: ScrollText },
    { name: 'settings-jobs-queue', label: t('nav.jobQueue'), icon: Hourglass },
    { name: 'settings-snapshot-sync', label: t('nav.snapshotSync'), icon: RefreshCcw },
    { name: 'settings-api-tokens', label: t('nav.apiTokens'), icon: KeySquare },
    { name: 'settings-server-backup', label: t('nav.serverBackup'), icon: DatabaseBackup },
])

// On phones the sections are a select above the content, which stays in view.
const current = computed({
    get: () => String(route.name ?? ''),
    set: (name: string) => { router.push({ name }) },
})
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- Page header -->
        <PageHeader :title="t('settings.title')" :description="t('settings.subtitle')" />

        <label class="flex flex-col gap-1.5 md:hidden">
            <span class="text-sm font-medium">{{ t('settings.section') }}</span>
            <NativeSelect v-model="current" class="w-full" data-testid="settings-section">
                <NativeSelectOption v-for="s in sections" :key="s.name" :value="s.name">{{ s.label }}</NativeSelectOption>
            </NativeSelect>
        </label>

        <div class="flex gap-8 min-h-0">

            <!-- Left nav -->
            <aside class="hidden w-52 shrink-0 md:block">
                <nav class="flex flex-col gap-1" :aria-label="t('settings.title')">
                    <RouterLink v-for="s in sections" :key="s.name" :to="{ name: s.name }"
                        class="flex items-center gap-3 rounded-md px-3 py-2 text-sm font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-accent-foreground"
                        active-class="bg-accent text-accent-foreground">
                        <component :is="s.icon" class="size-4 shrink-0" />
                        {{ s.label }}
                    </RouterLink>
                </nav>
            </aside>

            <!-- Sub-page content -->
            <div class="flex-1 min-w-0">
                <RouterView />
            </div>

        </div>
    </div>
</template>
