import { beforeEach, describe, expect, it } from 'vitest'
import {
    ONBOARDING_DISMISSED_KEY,
    isOnboardingDismissed,
    onboardingProgress,
    setOnboardingDismissed,
    useOnboardingDismissal,
} from './onboarding'

const none = { agent: 0, destination: 0, policy: 0, backup: 0, restore: 0 }

describe('onboardingProgress', () => {
    it('leads to the first step on an empty server', () => {
        const p = onboardingProgress(none)
        expect(p.done).toBe(0)
        expect(p.total).toBe(5)
        expect(p.complete).toBe(false)
        expect(p.steps.map((s) => s.id)).toEqual(['agent', 'destination', 'policy', 'backup', 'restore'])
        expect(p.steps.filter((s) => s.current).map((s) => s.id)).toEqual(['agent'])
        expect(p.steps.map((s) => s.number)).toEqual([1, 2, 3, 4, 5])
    })

    it('leads to the first open step, whatever was done out of order', () => {
        const p = onboardingProgress({ ...none, destination: 2, policy: 1 })
        expect(p.done).toBe(2)
        expect(p.steps.find((s) => s.current)?.id).toBe('agent')
        expect(p.steps.filter((s) => s.done).map((s) => s.id)).toEqual(['destination', 'policy'])
    })

    it('is complete when every step is done', () => {
        const p = onboardingProgress({ agent: 1, destination: 1, policy: 1, backup: 3, restore: 1 })
        expect(p.complete).toBe(true)
        expect(p.steps.some((s) => s.current)).toBe(false)
    })
})

describe('dismissal', () => {
    beforeEach(() => window.localStorage.clear())

    it('is remembered in this browser', () => {
        expect(isOnboardingDismissed()).toBe(false)
        setOnboardingDismissed(true)
        expect(window.localStorage.getItem(ONBOARDING_DISMISSED_KEY)).toBe('1')
        expect(isOnboardingDismissed()).toBe(true)
        setOnboardingDismissed(false)
        expect(isOnboardingDismissed()).toBe(false)
    })

    it('is shared by every user of the composable', () => {
        const a = useOnboardingDismissal()
        const b = useOnboardingDismissal()
        a.dismiss()
        expect(b.dismissed.value).toBe(true)
        b.show()
        expect(a.dismissed.value).toBe(false)
        expect(window.localStorage.getItem(ONBOARDING_DISMISSED_KEY)).toBeNull()
    })
})
