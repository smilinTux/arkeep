import { shallowRef } from 'vue'
import { createSharedComposable, useIntervalFn } from '@vueuse/core'

/**
 * NOW_INTERVAL_MS is how often relative times ("12s ago") are recomputed.
 * Short enough that a "last seen" in seconds does not drift far, long enough
 * that a page full of timestamps does not re-render often.
 */
export const NOW_INTERVAL_MS = 10_000

/**
 * useNow is one clock (milliseconds since the epoch) shared by every
 * component that shows a relative time: one timer for the whole page instead
 * of one per timestamp, started by the first user and stopped when the last
 * one unmounts.
 */
export const useNow = createSharedComposable(() => {
    const now = shallowRef(Date.now())
    useIntervalFn(() => {
        now.value = Date.now()
    }, NOW_INTERVAL_MS)
    return now
})
