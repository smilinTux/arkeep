<script setup lang="ts" generic="T extends { id: string }">
/**
 * ResponsiveList draws a list as a table, or as a stack of cards when the
 * list is narrow (phones, a settings column), from one column definition
 * (ListColumn). Each
 * column's content comes from the slot named after its key, so a cell is
 * written once and drawn in both layouts. On a card the title column leads,
 * the status column sits in the top corner next to the row actions, and the
 * other columns form one muted line; a column can also stay off the card.
 *
 * A row either opens a page (to), runs an action such as expanding it
 * (select), or does nothing. Sortable columns keep their header buttons in
 * the table and get a "Sort by" select above the cards.
 */
import { computed, useTemplateRef, type VNode } from 'vue'
import { RouterLink, useRouter, type RouteLocationRaw } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useElementSize, useMediaQuery } from '@vueuse/core'
import { cn } from '@/lib/utils'
import { Skeleton } from '@/components/ui/skeleton'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import {
    Table,
    TableBody,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
} from '@/components/ui/table'
import SortableTableHead from '@/components/shared/SortableTableHead.vue'
import type { ListSort } from '@/composables/useListSort'
import type { ListSelection } from '@/composables/useSelection'
import { Checkbox } from '@/components/ui/checkbox'
import type { ListColumn } from './listColumns'

const props = withDefaults(defineProps<{
    items: T[]
    columns: ListColumn[]
    loading?: boolean
    /** Rows drawn as skeletons while loading. */
    skeletonRows?: number
    /** The page a row opens. */
    to?: (item: T) => RouteLocationRaw
    /** What a row does when chosen, for rows that open no page. */
    select?: (item: T) => void
    /** Whether a row can be chosen at all (default: every row). */
    selectable?: (item: T) => boolean
    /** Accessible name of a row that opens a page or is chosen. */
    rowLabel?: (item: T) => string
    /** Whether the row shows its #detail slot under it. */
    expanded?: (item: T) => boolean
    /** Sort state of a server-sorted list (useListSort). */
    sort?: ListSort
    /** Row checkboxes for bulk actions (useSelection); none when undefined. */
    selection?: ListSelection<T>
    /** Name of a row in its checkbox's label; its rowLabel or id otherwise. */
    selectName?: (item: T) => string
    /** Accessible name of the list. */
    label?: string
    /** No border of its own, for a list inside a card or a bordered box. */
    flush?: boolean
}>(), {
    loading: false,
    skeletonRows: 5,
    to: undefined,
    select: undefined,
    selectable: undefined,
    rowLabel: undefined,
    expanded: undefined,
    sort: undefined,
    selection: undefined,
    selectName: undefined,
    label: undefined,
    flush: false,
})

const slots = defineSlots<{
    /** A cell; card is true when it is drawn on a phone card rather than in the table. */
    [column: string]: (props: { item: T; card: boolean }) => VNode[]
} & {
    /** Row actions, usually a DropdownMenu: last table column, top corner of a card. */
    actions?: (props: { item: T }) => VNode[]
    /** Shown under a row while expanded(item) is true. */
    detail?: (props: { item: T }) => VNode[]
    /** Shown instead of the rows when there are none. */
    empty?: () => VNode[]
}>()

const { t } = useI18n()
const router = useRouter()

// Cards when the list itself is narrow (a phone, or a column of a settings
// page), so the choice follows the room the list has rather than the window.
// Until the list is measured, and where it cannot be (tests), the window
// decides: cards below Tailwind's md breakpoint.
const CARDS_BELOW_PX = 576
const root = useTemplateRef<HTMLElement>('root')
const { width } = useElementSize(root)
const narrowWindow = useMediaQuery('(max-width: 47.99rem)')
const cards = computed(() => (width.value > 0 ? width.value < CARDS_BELOW_PX : narrowWindow.value))

const hasActions = computed(() => !!slots.actions)

// Container queries on the list (@container on its root): a lower priority
// column shows from 42rem (lg) or 56rem (xl) of list width.
const FROM: Record<NonNullable<ListColumn['from']>, string> = {
    lg: 'hidden @2xl:table-cell',
    xl: 'hidden @4xl:table-cell',
}

const tableColumnCount = computed(() => props.columns.length + (hasActions.value ? 1 : 0) + (props.selection ? 1 : 0))
const titleColumn = computed(() => props.columns.find((c) => c.mobile === 'title') ?? props.columns[0])
const statusColumns = computed(() => props.columns.filter((c) => c.mobile === 'status'))
const metaColumns = computed(() =>
    props.columns.filter((c) => c !== titleColumn.value && (c.mobile ?? 'meta') === 'meta'),
)

function selectLabel(item: T): string {
    return t('bulk.selectRow', { name: props.selectName?.(item) ?? props.rowLabel?.(item) ?? item.id })
}

function interactive(item: T): boolean {
    return !!(props.to || props.select) && (props.selectable?.(item) ?? true)
}

// The title of an interactive card is a link or a button stretched over the
// whole card, so the card opens on a tap anywhere outside its own controls.
const STRETCHED = "outline-none after:absolute after:inset-0 after:content-[''] focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-ring"

function titleTag(item: T) {
    if (!interactive(item)) return 'span'
    return props.to ? RouterLink : 'button'
}

function titleAttrs(item: T): Record<string, unknown> {
    if (!interactive(item)) return {}
    const common = { 'data-row-link': '', 'aria-label': props.rowLabel?.(item) }
    if (props.to) return { ...common, to: props.to(item), class: STRETCHED }
    return {
        ...common,
        type: 'button',
        class: `${STRETCHED} text-left`,
        'aria-expanded': props.expanded ? props.expanded(item) : undefined,
        onClick: () => choose(item),
    }
}

// A cell without a slot shows the item's field of the same key.
function field(item: T, key: string): unknown {
    return (item as Record<string, unknown>)[key]
}

function choose(item: T) {
    if (!interactive(item)) return
    if (props.to) router.push(props.to(item))
    else props.select?.(item)
}

// ── Phone sort menu ──────────────────────────────────────────────────────────

const sortOptions = computed(() => {
    if (!props.sort) return []
    const options = props.columns
        .filter((c) => c.sort)
        .flatMap((c) => (['asc', 'desc'] as const).map((order) => ({
            value: `${c.sort}:${order}`,
            label: t(order === 'asc' ? 'list.sortAsc' : 'list.sortDesc', { label: c.label ?? c.key }),
        })))
    // A list without a default sort column shows the server's order until one is chosen.
    return props.sort.sortKey.value ? options : [{ value: '', label: t('list.defaultOrder') }, ...options]
})

const sortValue = computed({
    get: () => (props.sort?.sortKey.value ? `${props.sort.sortKey.value}:${props.sort.sortOrder.value}` : ''),
    set: (value: string) => {
        const [key, order] = value.split(':')
        if (key && (order === 'asc' || order === 'desc')) props.sort?.set(key, order)
    },
})
</script>

<template>
    <div ref="root" class="@container min-w-0">
        <!-- ── Narrow: cards ───────────────────────────────────────────────── -->
        <div v-if="cards" class="flex flex-col gap-3" data-testid="list-cards">
            <label v-if="sortOptions.length && items.length > 1" class="flex items-center gap-2 text-sm text-muted-foreground">
                <span class="shrink-0">{{ t('list.sortBy') }}</span>
                <NativeSelect v-model="sortValue" class="h-8 w-auto py-1" data-testid="list-sort">
                    <NativeSelectOption v-for="o in sortOptions" :key="o.value" :value="o.value">{{ o.label }}</NativeSelectOption>
                </NativeSelect>
            </label>

            <label v-if="selection?.any.value" class="flex items-center gap-2 px-4 text-sm text-muted-foreground">
                <Checkbox :model-value="selection.allState.value" :disabled="loading" data-testid="select-all"
                    @update:model-value="selection.toggleAll()" />
                {{ t('bulk.selectAll') }}
            </label>

            <div :class="{ 'rounded-md border': !flush }">
                <ul v-if="loading" class="divide-y" :aria-label="label" aria-busy="true">
                    <li v-for="n in skeletonRows" :key="n" class="flex flex-col gap-2 px-4 py-3">
                        <Skeleton class="h-4 w-2/3" />
                        <Skeleton class="h-3 w-1/2" />
                    </li>
                </ul>

                <div v-else-if="items.length === 0">
                    <slot name="empty" />
                </div>

                <ul v-else class="divide-y" :aria-label="label">
                    <li v-for="item in items" :key="item.id" data-testid="list-card"
                        class="relative flex items-start gap-2 px-4 py-3 transition-colors"
                        :class="{ 'hover:bg-muted/50 has-[[data-row-link]:focus-visible]:bg-muted/50': interactive(item) }">
                        <Checkbox v-if="selection?.selectable(item)" class="relative z-10 mt-1 mr-1"
                            :model-value="selection.isSelected(item)" :aria-label="selectLabel(item)" data-testid="select-row"
                            @update:model-value="selection.toggle(item, $event === true)" />
                        <div class="flex min-w-0 flex-1 flex-col gap-1">
                            <div class="flex items-start justify-between gap-2">
                                <div class="min-w-0 break-words font-medium" :class="titleColumn?.class">
                                    <!-- A link or button covering the whole card (after:inset-0); other controls sit above it -->
                                    <component :is="titleTag(item)" v-bind="titleAttrs(item)">
                                        <slot v-if="$slots[titleColumn!.key]" :name="titleColumn!.key" :item="item" :card="true" />
                                        <template v-else>{{ field(item, titleColumn!.key) }}</template>
                                    </component>
                                </div>
                                <div v-for="c in statusColumns" :key="c.key"
                                    class="relative z-10 flex shrink-0 items-center gap-1.5 empty:hidden">
                                    <slot :name="c.key" :item="item" :card="true" />
                                </div>
                            </div>
                            <div v-if="metaColumns.length"
                                class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-sm text-muted-foreground [&_a]:relative [&_a]:z-10 [&_button]:relative [&_button]:z-10">
                                <div v-for="c in metaColumns" :key="c.key" :data-column="c.key"
                                    class="flex min-w-0 items-center gap-1.5 empty:hidden [:not(:empty)~&:not(:empty)]:before:content-['·']" :class="c.class">
                                    <!-- The trailing space keeps label and value apart for screen readers -->
                                    <span v-if="c.mobileLabel && c.label">{{ `${c.label} ` }}</span>
                                    <slot v-if="$slots[c.key]" :name="c.key" :item="item" :card="true" />
                                    <template v-else>{{ field(item, c.key) }}</template>
                                </div>
                            </div>
                            <div v-if="expanded?.(item) && $slots.detail" class="relative z-10 mt-1 overflow-hidden rounded-md bg-muted/30">
                                <slot name="detail" :item="item" />
                            </div>
                        </div>
                        <div v-if="hasActions" class="relative z-10 -my-1 -mr-2 shrink-0">
                            <slot name="actions" :item="item" />
                        </div>
                    </li>
                </ul>
            </div>
        </div>

        <!-- ── Wide: table ─────────────────────────────────────────────────── -->
        <!-- w-0 min-w-full: a table wider than the page scrolls inside it instead of widening it -->
        <div v-else class="w-0 min-w-full overflow-x-auto" :class="{ 'rounded-md border': !flush }" data-testid="list-table">
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead v-if="selection" class="w-10">
                            <Checkbox :model-value="selection.allState.value" :disabled="loading || !selection.any.value"
                                :aria-label="t('bulk.selectAll')" data-testid="select-all"
                                @update:model-value="selection.toggleAll()" />
                        </TableHead>
                        <template v-for="c in columns" :key="c.key">
                            <SortableTableHead v-if="sort && c.sort" :label="c.label ?? ''"
                                :class="cn(c.from && FROM[c.from], c.headClass)"
                                :active="sort.sortKey.value === c.sort" :order="sort.sortOrder.value"
                                @toggle="sort.toggle(c.sort, c.sortFirst)" />
                            <TableHead v-else :class="cn(c.from && FROM[c.from], c.headClass)" :title="c.title">
                                {{ c.label }}
                            </TableHead>
                        </template>
                        <TableHead v-if="hasActions" class="w-13">
                            <span class="sr-only">{{ t('list.actions') }}</span>
                        </TableHead>
                    </TableRow>
                </TableHeader>

                <TableBody>
                    <template v-if="loading">
                        <TableRow v-for="n in skeletonRows" :key="n">
                            <TableCell v-if="selection" />
                            <TableCell v-for="c in columns" :key="c.key" :class="c.from && FROM[c.from]">
                                <Skeleton class="h-4 w-full" />
                            </TableCell>
                            <TableCell v-if="hasActions" />
                        </TableRow>
                    </template>

                    <TableRow v-else-if="items.length === 0" class="hover:bg-transparent">
                        <TableCell :colspan="tableColumnCount">
                            <slot name="empty" />
                        </TableCell>
                    </TableRow>

                    <template v-else>
                        <template v-for="item in items" :key="item.id">
                            <TableRow :class="{ 'cursor-pointer': interactive(item) }"
                                :tabindex="interactive(item) ? 0 : undefined"
                                :role="!interactive(item) ? undefined : to ? 'link' : 'button'"
                                :aria-label="interactive(item) ? rowLabel?.(item) : undefined"
                                :aria-expanded="interactive(item) && select && expanded ? expanded(item) : undefined"
                                @click="choose(item)"
                                @keyup.enter.self="choose(item)">
                                <!-- Checking a row does not open it -->
                                <TableCell v-if="selection" @click.stop @keyup.enter.stop>
                                    <Checkbox v-if="selection.selectable(item)" :model-value="selection.isSelected(item)"
                                        :aria-label="selectLabel(item)" data-testid="select-row"
                                        @update:model-value="selection.toggle(item, $event === true)" />
                                </TableCell>
                                <TableCell v-for="c in columns" :key="c.key" :class="cn(c.from && FROM[c.from], c.class)">
                                    <slot v-if="$slots[c.key]" :name="c.key" :item="item" :card="false" />
                                    <template v-else>{{ field(item, c.key) }}</template>
                                </TableCell>
                                <!-- Row actions do not open the row -->
                                <TableCell v-if="hasActions" class="text-right" @click.stop @keyup.enter.stop>
                                    <slot name="actions" :item="item" />
                                </TableCell>
                            </TableRow>
                            <TableRow v-if="expanded?.(item) && $slots.detail" class="hover:bg-transparent">
                                <!-- Cells do not wrap by default: a long detail would push the other columns out of view -->
                                <TableCell :colspan="tableColumnCount" class="bg-muted/30 p-0 whitespace-normal">
                                    <slot name="detail" :item="item" />
                                </TableCell>
                            </TableRow>
                        </template>
                    </template>
                </TableBody>
            </Table>
        </div>
    </div>
</template>
