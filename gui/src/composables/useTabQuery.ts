import { computed, type WritableComputedRef } from 'vue'
import { useRoute, useRouter, type LocationQuery } from 'vue-router'

/**
 * useTabQuery keeps the open tab of a detail page in the URL (?tab=retention),
 * so a tab can be linked to, bookmarked and reopened with the back button.
 * The default tab is left out of the URL; an unknown value falls back to it.
 * Switching tabs replaces the history entry instead of pushing one, so the
 * back button leaves the page rather than walking through its tabs.
 */
export function useTabQuery<T extends string>(
    tabs: readonly T[] | (() => readonly T[]),
    fallback: T,
    param = 'tab',
): WritableComputedRef<T> {
    const route = useRoute()
    const router = useRouter()
    const list = () => (typeof tabs === 'function' ? tabs() : tabs)

    return computed<T>({
        get() {
            const raw = route.query[param]
            const value = Array.isArray(raw) ? raw[0] : raw
            return value && list().includes(value as T) ? (value as T) : fallback
        },
        set(value) {
            const query: LocationQuery = { ...route.query }
            if (value === fallback) delete query[param]
            else query[param] = value
            router.replace({ query, hash: route.hash })
        },
    })
}
