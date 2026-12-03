<script setup lang="ts">
/**
 * SnapshotFileTree lists a snapshot one directory level at a time, as a
 * WAI-ARIA tree (reka-ui Tree): arrow keys move and open folders, Space
 * selects, Enter opens a folder or selects a file, typing jumps to a name.
 * Folders come first, names sort naturally (file-2 before file-10), and a
 * filter narrows what is loaded without fetching anything.
 *
 * Selecting a folder records only its own path: restic restore --include and
 * the ZIP download take a folder whole, so its contents need not be listed.
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { TreeItem, TreeRoot } from 'reka-ui'
import { ChevronRight, Download, File, Folder, FolderInput, FolderOpen, History, LoaderCircle } from '@lucide/vue'
import { formatBytes, formatDateTime } from '@/lib/format'
import { baseName, isBelow, isPathSelected, nameMatches, sortEntries } from '@/lib/snapshotTree'
import { cn } from '@/lib/utils'
import type { SnapshotFileEntry } from '@/types'
import { apiErrorMessage } from '@/services/api'

const props = withDefaults(defineProps<{
  // entries are the children of the folder the tree starts at.
  entries: SnapshotFileEntry[]
  modelValue: string[]
  // loadChildren fetches the direct children of a directory on demand. The tree
  // loads one level at a time so huge snapshots stay responsive.
  loadChildren: (path: string) => Promise<SnapshotFileEntry[]>
  // selectable shows the selection checkboxes.
  selectable?: boolean
  // downloadable shows a download button on every row, emitting download.
  downloadable?: boolean
  // openable shows an "open folder" button on folders, emitting open, so the
  // page can make that folder the top of the tree.
  openable?: boolean
  // versioned shows a "versions" button on files, emitting versions.
  versioned?: boolean
  // filter hides loaded entries whose name does not contain it (folders stay
  // when something inside them matches).
  filter?: string
  // compact drops the modified column, for narrow containers such as a sheet.
  compact?: boolean
  // label names the tree for screen readers.
  label?: string
}>(), { selectable: true, downloadable: false, openable: false, versioned: false, filter: '', compact: false, label: undefined })

const emit = defineEmits<{
  'update:modelValue': [value: string[]]
  download: [entry: SnapshotFileEntry]
  open: [entry: SnapshotFileEntry]
  versions: [entry: SnapshotFileEntry]
}>()

const { t } = useI18n()

// Lazy-loading state, keyed by directory path.
const childrenByPath = ref(new Map<string, SnapshotFileEntry[]>())
const expanded = ref<string[]>([])
const loading = ref(new Set<string>())
const errors = ref(new Map<string, string>())

// Reset all internal state whenever a fresh listing is loaded.
watch(() => props.entries, () => {
  childrenByPath.value = new Map()
  expanded.value = []
  loading.value = new Set()
  errors.value = new Map()
})

// visible holds the paths that pass the filter: a match, or a folder with a
// match somewhere among its loaded descendants. Null when nothing is filtered.
const visible = computed<Set<string> | null>(() => {
  if (!props.filter.trim()) return null
  const keep = new Set<string>()
  const walk = (entries: SnapshotFileEntry[]): boolean => {
    let any = false
    for (const e of entries) {
      const inside = e.type === 'dir' && walk(childrenByPath.value.get(e.path) ?? [])
      if (inside || nameMatches(e.path, props.filter)) {
        keep.add(e.path)
        any = true
      }
    }
    return any
  }
  walk(props.entries)
  return keep
})

function shown(entries: SnapshotFileEntry[]): SnapshotFileEntry[] {
  const keep = visible.value
  return sortEntries(keep ? entries.filter(e => keep.has(e.path)) : entries)
}

// Sorted, filtered children per loaded folder, built once per change so the
// tree does not sort on every render.
const childrenShown = computed(() => {
  const out = new Map<string, SnapshotFileEntry[]>()
  for (const [path, children] of childrenByPath.value) out.set(path, shown(children))
  return out
})
const rootItems = computed(() => shown(props.entries))

const NO_CHILDREN: SnapshotFileEntry[] = []
// A folder always reports children (an empty list until loaded), so the tree
// marks it expandable and lets it open; a file has none.
function getChildren(entry: SnapshotFileEntry): SnapshotFileEntry[] | undefined {
  return entry.type === 'dir' ? (childrenShown.value.get(entry.path) ?? NO_CHILDREN) : undefined
}

async function load(path: string) {
  if (childrenByPath.value.has(path) || loading.value.has(path)) return
  loading.value = new Set(loading.value).add(path)
  const nextErrors = new Map(errors.value)
  nextErrors.delete(path)
  errors.value = nextErrors
  try {
    const children = await props.loadChildren(path)
    childrenByPath.value = new Map(childrenByPath.value).set(path, children)
  } catch (e: any) {
    errors.value = new Map(errors.value).set(path, apiErrorMessage(e, t('fileTree.loadDirFailed')))
    // Close it again so opening it retries.
    expanded.value = expanded.value.filter(p => p !== path)
  } finally {
    const next = new Set(loading.value)
    next.delete(path)
    loading.value = next
  }
}

// --- Events from the tree ------------------------------------------------------

interface TreeEvent { detail: { originalEvent: Event; isExpanded: boolean }; preventDefault: () => void }

// onToggle runs before the tree opens or closes a folder (click, arrow keys):
// opening a folder for the first time loads it.
function onToggle(ev: TreeEvent, entry: SnapshotFileEntry) {
  if (entry.type === 'dir' && !ev.detail.isExpanded) load(entry.path)
}

// onSelect replaces the tree's own selection with ours (a folder selects what
// is inside it). A click selects a file and only opens a folder; Space
// selects either; Enter opens a folder or selects a file.
function onSelect(ev: TreeEvent, entry: SnapshotFileEntry) {
  ev.preventDefault()
  const orig = ev.detail.originalEvent
  const key = orig instanceof KeyboardEvent ? orig.key : null
  if (entry.type === 'dir' && key === 'Enter') {
    toggleExpanded(entry)
    return
  }
  if (entry.type === 'dir' && key === null) return
  if (props.selectable) toggleSelected(entry)
}

function toggleExpanded(entry: SnapshotFileEntry) {
  if (expanded.value.includes(entry.path)) {
    expanded.value = expanded.value.filter(p => p !== entry.path)
  } else {
    expanded.value = [...expanded.value, entry.path]
    load(entry.path)
  }
}

// --- Selection ---------------------------------------------------------------

function ancestorSelected(path: string): boolean {
  return props.modelValue.some(p => isBelow(path, p))
}

function isChecked(path: string): boolean {
  return isPathSelected(path, props.modelValue)
}

function isIndeterminate(entry: SnapshotFileEntry): boolean {
  if (entry.type !== 'dir' || isChecked(entry.path)) return false
  return props.modelValue.some(p => isBelow(p, entry.path))
}

function toggleSelected(entry: SnapshotFileEntry) {
  const path = entry.path
  // A node whose ancestor is selected is locked; change the ancestor instead.
  if (ancestorSelected(path)) return
  if (props.modelValue.includes(path)) {
    emit('update:modelValue', props.modelValue.filter(p => p !== path && !isBelow(p, path)))
  } else {
    // Drop now-redundant descendant selections, then add this path.
    emit('update:modelValue', [...props.modelValue.filter(p => !isBelow(p, path)), path])
  }
}

// The tree's model mirrors ours, so every checked row reports aria-selected.
const selectedItems = computed(() => {
  if (props.modelValue.length === 0) return []
  const out: SnapshotFileEntry[] = []
  const walk = (entries: SnapshotFileEntry[]) => {
    for (const e of entries) {
      if (isChecked(e.path)) out.push(e)
      if (e.type === 'dir') walk(childrenByPath.value.get(e.path) ?? [])
    }
  }
  walk(props.entries)
  return out
})

function getKey(entry: SnapshotFileEntry): string {
  return entry.path
}

// A row has at most two buttons: open or versions, and download.
const actionCount = computed(() => (props.openable || props.versioned ? 1 : 0) + (props.downloadable ? 1 : 0))
const actionWidth = computed(() => (actionCount.value === 2 ? 'w-15' : 'w-7'))

const actionClass = 'inline-flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground pointer-fine:opacity-0 pointer-fine:group-hover:opacity-100 pointer-fine:group-focus-visible:opacity-100 transition-opacity'
</script>

<template>
  <div class="text-sm">
    <!-- Column titles: visual only, the tree items carry the same text. -->
    <div aria-hidden="true"
      class="sticky top-0 z-10 flex h-9 items-center gap-2 border-b sm:gap-3 bg-card/95 px-3 text-xs font-medium text-muted-foreground backdrop-blur supports-[backdrop-filter]:bg-card/80">
      <span class="min-w-0 flex-1" :class="selectable ? 'pl-12' : 'pl-6'">{{ t('fileTree.colName') }}</span>
      <span class="w-16 text-right sm:w-20">{{ t('fileTree.colSize') }}</span>
      <span v-if="!compact" class="hidden w-44 md:block">{{ t('fileTree.colModified') }}</span>
      <span v-if="actionCount" class="hidden sm:block" :class="actionWidth" />
    </div>

    <p v-if="visible && rootItems.length === 0" class="px-3 py-8 text-center text-muted-foreground">
      {{ t('fileTree.noMatch', { filter: filter.trim() }) }}
    </p>
    <TreeRoot
      v-else
      v-slot="{ flattenItems }"
      v-model:expanded="expanded"
      :items="rootItems"
      :get-key="getKey"
      :get-children="getChildren"
      :model-value="selectedItems"
      multiple
      class="py-1"
      :aria-label="label ?? t('fileTree.label')"
    >
      <TreeItem
        v-for="item in flattenItems"
        :key="item._id"
        v-slot="{ isExpanded }"
        v-bind="item.bind"
        :class="cn(
          'group flex min-h-9 cursor-default items-center gap-2 px-3 outline-none select-none sm:gap-3',
          'hover:bg-muted/60 focus-visible:bg-muted/60 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
          // Only rows chosen directly are tinted; their contents are selected
          // too (aria-selected) but stay plain so the choice reads clearly.
          modelValue.includes(item.value.path) && 'bg-accent/70 hover:bg-accent focus-visible:bg-accent',
        )"
        :title="item.value.path"
        @select="onSelect($event as unknown as TreeEvent, item.value)"
        @toggle="onToggle($event as unknown as TreeEvent, item.value)"
      >
        <div class="flex min-w-0 flex-1 items-center gap-2"
          :style="{ paddingLeft: `calc(${item.level - 1} * 1.15rem)` }">
          <!-- Open/closed indicator, or a spinner while the folder loads -->
          <span class="flex size-4 shrink-0 items-center justify-center text-muted-foreground" aria-hidden="true">
            <LoaderCircle v-if="loading.has(item.value.path)" class="size-4 motion-safe:animate-spin" />
            <ChevronRight v-else-if="item.value.type === 'dir'"
              :class="['size-4 motion-safe:transition-transform', isExpanded && 'rotate-90']" />
          </span>

          <!-- Selection: a 24 px target around the box. Screen readers and the
               keyboard use the row itself (Space), which reports aria-selected. -->
          <label v-if="selectable" class="-m-1 flex size-6 shrink-0 cursor-pointer items-center justify-center"
            aria-hidden="true" @click.stop>
            <input type="checkbox" tabindex="-1" :checked="isChecked(item.value.path)"
              :indeterminate="isIndeterminate(item.value)" :disabled="ancestorSelected(item.value.path)"
              class="size-4 cursor-pointer accent-primary disabled:cursor-not-allowed disabled:opacity-60 dark:scheme-dark"
              @change="toggleSelected(item.value)" />
          </label>

          <FolderOpen v-if="item.value.type === 'dir' && isExpanded" aria-hidden="true"
            class="size-4 shrink-0 fill-muted text-muted-foreground" />
          <Folder v-else-if="item.value.type === 'dir'" aria-hidden="true"
            class="size-4 shrink-0 fill-muted text-muted-foreground" />
          <File v-else aria-hidden="true" class="size-4 shrink-0 text-muted-foreground" />

          <span class="truncate" :class="item.value.type === 'dir' && 'font-medium'">{{ baseName(item.value.path) }}</span>

          <span v-if="errors.has(item.value.path)" class="truncate text-xs text-status-failing">
            {{ errors.get(item.value.path) }}
          </span>
          <span v-else-if="isExpanded && childrenByPath.get(item.value.path)?.length === 0"
            class="shrink-0 text-xs text-muted-foreground">{{ t('fileTree.emptyFolder') }}</span>
        </div>

        <span class="w-16 shrink-0 text-right text-muted-foreground tabular-nums sm:w-20">
          <template v-if="item.value.type === 'file'">{{ formatBytes(item.value.size) }}</template>
        </span>
        <span v-if="!compact" class="hidden w-44 shrink-0 text-muted-foreground tabular-nums md:block">
          {{ item.value.mtime ? formatDateTime(item.value.mtime) : '' }}
        </span>

        <!-- Hidden on phones: rows stay readable there, and the selection
             bar downloads what is selected. -->
        <span v-if="actionCount" class="hidden shrink-0 items-center justify-end gap-1 sm:flex"
          :class="actionWidth">
          <!-- Pointer shortcuts: the selection bar offers the same actions
               from the keyboard, so these stay out of the tab order. -->
          <button v-if="openable && item.value.type === 'dir'" type="button" tabindex="-1" :class="actionClass"
            :aria-label="t('fileTree.openAria', { name: baseName(item.value.path) })" :title="t('fileTree.open')"
            @click.stop="emit('open', item.value)">
            <FolderInput class="size-4" aria-hidden="true" />
          </button>
          <button v-if="versioned && item.value.type === 'file'" type="button" tabindex="-1" :class="actionClass"
            :aria-label="t('fileTree.versionsAria', { name: baseName(item.value.path) })" :title="t('fileTree.versions')"
            @click.stop="emit('versions', item.value)">
            <History class="size-4" aria-hidden="true" />
          </button>
          <button v-if="downloadable" type="button" tabindex="-1" :class="actionClass"
            :aria-label="item.value.type === 'dir' ? t('fileTree.downloadAsZipAria', { name: baseName(item.value.path) }) : t('fileTree.downloadAria', { name: baseName(item.value.path) })"
            :title="item.value.type === 'dir' ? t('fileTree.downloadAsZip') : t('fileTree.download')"
            @click.stop="emit('download', item.value)">
            <Download class="size-4" aria-hidden="true" />
          </button>
        </span>
      </TreeItem>
    </TreeRoot>
  </div>
</template>
