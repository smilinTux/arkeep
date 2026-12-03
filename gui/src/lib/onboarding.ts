/**
 * The getting-started checklist of the dashboard: five steps from an empty
 * server to a backup that is known to restore. Each step is done when the
 * server holds what it asks for, so the checklist follows what admins do
 * anywhere in the app, not only through it.
 */

import { readonly, ref } from 'vue'

export type OnboardingStepId = 'agent' | 'destination' | 'policy' | 'backup' | 'restore'

export const ONBOARDING_STEPS: readonly OnboardingStepId[] = ['agent', 'destination', 'policy', 'backup', 'restore']

/** How many of each thing the server holds (backups and restores: succeeded jobs). */
export type OnboardingCounts = Record<OnboardingStepId, number>

export interface OnboardingStep {
    id: OnboardingStepId
    /** 1 to 5, as shown. */
    number: number
    done: boolean
    /** The first step not done yet: the one the checklist leads to. */
    current: boolean
}

export interface OnboardingProgress {
    steps: OnboardingStep[]
    done: number
    total: number
    complete: boolean
}

export function onboardingProgress(counts: OnboardingCounts): OnboardingProgress {
    const firstOpen = ONBOARDING_STEPS.findIndex((id) => counts[id] <= 0)
    const steps = ONBOARDING_STEPS.map((id, i) => ({
        id,
        number: i + 1,
        done: counts[id] > 0,
        current: i === firstOpen,
    }))
    const done = steps.filter((s) => s.done).length
    return { steps, done, total: steps.length, complete: done === steps.length }
}

export const ONBOARDING_DISMISSED_KEY = 'arkeep:onboarding-dismissed'

/** Whether the admin hid the checklist in this browser. Storage can be unavailable: then it shows. */
export function isOnboardingDismissed(): boolean {
    try {
        return window.localStorage.getItem(ONBOARDING_DISMISSED_KEY) === '1'
    } catch {
        return false
    }
}

/** Hides the checklist in this browser, or shows it again. Best effort. */
export function setOnboardingDismissed(dismissed: boolean): void {
    try {
        if (dismissed) window.localStorage.setItem(ONBOARDING_DISMISSED_KEY, '1')
        else window.localStorage.removeItem(ONBOARDING_DISMISSED_KEY)
    } catch {
        // Hiding is a convenience; private windows may refuse it.
    }
}

// One flag for the dashboard checklist and the palette action that shows it again.
const dismissed = ref(isOnboardingDismissed())

export function useOnboardingDismissal() {
    return {
        dismissed: readonly(dismissed),
        dismiss: () => {
            dismissed.value = true
            setOnboardingDismissed(true)
        },
        show: () => {
            dismissed.value = false
            setOnboardingDismissed(false)
        },
    }
}
