<script setup lang="ts">
/**
 * PageHeader is the top of every list and detail page: an optional back
 * link, the title with its status badges, a description, and the page's
 * actions. Actions are declared as data so the header can place them by
 * width: from the lg breakpoint the primary and secondary actions are buttons and
 * the rest sit in an overflow menu; on phones only the primary action stays
 * a button (icon only) and everything else moves into the overflow menu, so
 * every action is reachable at 360 px. Destructive actions always live in
 * the overflow menu, after a separator.
 */
import { computed } from 'vue'
import { useRouter, type RouteLocationRaw } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowLeft, Ellipsis, LoaderCircle } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import type { PageAction } from './pageActions'

const props = withDefaults(defineProps<{
    title?: string
    description?: string
    /** Where the back arrow leads; no arrow when unset. */
    back?: RouteLocationRaw
    backLabel?: string
    actions?: PageAction[]
    /** Show skeletons for the title and description while the object loads. */
    loading?: boolean
}>(), {
    title: undefined,
    description: undefined,
    back: undefined,
    backLabel: undefined,
    actions: () => [],
    loading: false,
})

const { t } = useI18n()
const router = useRouter()

const visible = computed(() => props.actions.filter((a) => !a.hidden))
const primary = computed(() => visible.value.filter((a) => a.kind === 'primary'))
const secondary = computed(() => visible.value.filter((a) => (a.kind ?? 'secondary') === 'secondary'))
const menuOnly = computed(() => visible.value.filter((a) => a.kind === 'menu'))
const destructive = computed(() => visible.value.filter((a) => a.kind === 'destructive'))
// The overflow button is needed on wide screens only when some action never
// becomes a button there.
const menuOnWide = computed(() => menuOnly.value.length + destructive.value.length > 0)
const hasMenu = computed(() => menuOnWide.value || secondary.value.length > 0)
</script>

<template>
    <header class="flex items-start gap-2 sm:gap-3" data-testid="page-header">
        <Button v-if="back" variant="ghost" size="icon" class="-ml-2 shrink-0 sm:ml-0"
            :aria-label="backLabel ?? t('common.back')" @click="router.push(back)">
            <ArrowLeft class="size-4" aria-hidden="true" />
        </Button>

        <div class="min-w-0 flex-1">
            <div v-if="loading" class="flex flex-col gap-1.5 pt-1">
                <Skeleton class="h-6 w-48 max-w-full" />
                <Skeleton class="h-4 w-32 max-w-full" />
            </div>
            <template v-else>
                <div class="flex flex-wrap items-center gap-x-2.5 gap-y-1">
                    <h1 class="min-w-0 break-words text-xl font-semibold tracking-tight sm:text-2xl">
                        <slot name="title">{{ title }}</slot>
                    </h1>
                    <slot name="status" />
                </div>
                <div v-if="description || $slots.description" class="mt-0.5 text-sm text-muted-foreground">
                    <slot name="description">{{ description }}</slot>
                </div>
            </template>
        </div>

        <div class="flex shrink-0 items-center gap-2">
            <!-- Always-visible compact controls, such as the refresh button -->
            <slot name="extra" />

            <!-- The span carries the tooltip: a disabled button gets no pointer events -->
            <span v-for="a in secondary" :key="a.key" class="hidden lg:inline-flex"
                :title="a.disabled && a.disabledReason ? a.disabledReason : a.hint"
                :tabindex="a.disabled && a.disabledReason ? 0 : undefined">
                <Button variant="outline" size="sm" :data-testid="a.key" :disabled="a.disabled || a.busy"
                    @click="a.onSelect()">
                    <LoaderCircle v-if="a.busy" class="size-4 motion-safe:animate-spin" aria-hidden="true" />
                    <component :is="a.icon" v-else-if="a.icon" class="size-4" aria-hidden="true" />
                    {{ a.label }}
                </Button>
            </span>

            <span v-for="a in primary" :key="a.key" class="inline-flex"
                :title="a.disabled && a.disabledReason ? a.disabledReason : a.hint"
                :tabindex="a.disabled && a.disabledReason ? 0 : undefined">
                <Button size="sm" :data-testid="a.key" :disabled="a.disabled || a.busy"
                    :aria-label="a.icon ? a.label : undefined" @click="a.onSelect()">
                    <LoaderCircle v-if="a.busy" class="size-4 motion-safe:animate-spin" aria-hidden="true" />
                    <component :is="a.icon" v-else-if="a.icon" class="size-4" aria-hidden="true" />
                    <!-- With an icon, the label hides on phones; aria-label keeps the name -->
                    <span :class="{ 'sr-only sm:not-sr-only': a.icon }">{{ a.label }}</span>
                </Button>
            </span>

            <DropdownMenu v-if="hasMenu">
                <DropdownMenuTrigger as-child>
                    <Button variant="outline" size="icon" :class="{ 'lg:hidden': !menuOnWide }"
                        :aria-label="t('common.moreActions')" data-testid="page-actions-menu">
                        <Ellipsis class="size-4" aria-hidden="true" />
                    </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" class="min-w-48">
                    <!-- Secondary actions are buttons on wide screens: only list them on phones -->
                    <DropdownMenuItem v-for="a in secondary" :key="a.key" class="lg:hidden"
                        :data-testid="`${a.key}-item`" :disabled="a.disabled || a.busy" @select="a.onSelect()">
                        <component :is="a.icon" v-if="a.icon" aria-hidden="true" />
                        <span class="flex flex-col">
                            {{ a.label }}
                            <span v-if="a.disabled && a.disabledReason" class="text-xs text-muted-foreground">{{ a.disabledReason }}</span>
                        </span>
                    </DropdownMenuItem>
                    <DropdownMenuSeparator v-if="secondary.length && menuOnly.length" class="lg:hidden" />
                    <DropdownMenuItem v-for="a in menuOnly" :key="a.key" :data-testid="`${a.key}-item`"
                        :disabled="a.disabled || a.busy" @select="a.onSelect()">
                        <component :is="a.icon" v-if="a.icon" aria-hidden="true" />
                        {{ a.label }}
                    </DropdownMenuItem>
                    <template v-if="destructive.length">
                        <DropdownMenuSeparator v-if="menuOnly.length" />
                        <DropdownMenuSeparator v-else-if="secondary.length" class="lg:hidden" />
                        <DropdownMenuItem v-for="a in destructive" :key="a.key" variant="destructive"
                            :data-testid="`${a.key}-item`" :disabled="a.disabled || a.busy" @select="a.onSelect()">
                            <component :is="a.icon" v-if="a.icon" aria-hidden="true" />
                            {{ a.label }}
                        </DropdownMenuItem>
                    </template>
                </DropdownMenuContent>
            </DropdownMenu>
        </div>
    </header>
</template>
