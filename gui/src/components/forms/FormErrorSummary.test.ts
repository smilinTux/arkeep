import { describe, expect, it } from 'vitest'
import { mountPage } from '@/test/mount'
import FormErrorSummary from './FormErrorSummary.vue'

describe('FormErrorSummary', () => {
    it('is hidden without errors', async () => {
        const { wrapper } = await mountPage(FormErrorSummary, { props: { sections: [] } })
        expect(wrapper.find('[data-testid="form-error-summary"]').exists()).toBe(false)
    })

    it('lists the messages of each section and of fields outside any section', async () => {
        const { wrapper } = await mountPage(FormErrorSummary, {
            props: {
                sections: [{ id: 's-retention', label: 'Retention', invalid: true, messages: ['Pick a schedule.'] }],
                other: ['Expected string, received undefined'],
            },
        })
        expect(wrapper.findAll('button').map((b) => b.text())).toEqual(['Retention'])
        expect(wrapper.findAll('[data-testid="form-error-messages"] li').map((li) => li.text())).toEqual([
            'Retention: Pick a schedule.',
            'Expected string, received undefined',
        ])
    })

    it('shows an error that belongs to no section', async () => {
        const { wrapper } = await mountPage(FormErrorSummary, { props: { sections: [], other: ['Something is wrong.'] } })
        expect(wrapper.find('[data-testid="form-error-summary"]').text()).toContain('Something is wrong.')
    })
})
