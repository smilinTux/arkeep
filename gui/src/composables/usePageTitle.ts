import { onUnmounted, reactive, toValue, watchEffect, type MaybeRefOrGetter } from 'vue'
import { useRoute } from 'vue-router'

// Names of the objects shown by detail pages, by route path.
const titles = reactive(new Map<string, string>())

/**
 * usePageTitle names the object a detail page shows ("nas-01" rather than
 * "Agent Details"), for the last breadcrumb and the browser tab title. The
 * name is dropped when the page unmounts.
 */
export function usePageTitle(title: MaybeRefOrGetter<string | null | undefined>): void {
    const path = useRoute().path
    watchEffect(() => {
        const value = toValue(title)
        if (value) titles.set(path, value)
        else titles.delete(path)
    })
    onUnmounted(() => titles.delete(path))
}

/** The name a detail page gave for path, if any. */
export function pageTitleFor(path: string): string | undefined {
    return titles.get(path)
}
