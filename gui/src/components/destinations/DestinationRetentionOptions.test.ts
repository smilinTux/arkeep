import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mountPage, submitForm } from '@/test/mount'
import { api } from '@/services/api'
import type { Destination } from '@/types'
import DestinationSheet from './DestinationSheet.vue'

vi.mock('@/services/api', async (importActual) => ({
    ...(await importActual<typeof import('@/services/api')>()),
    api: vi.fn(),
}))

type Wrapper = Awaited<ReturnType<typeof mountPage>>['wrapper']

async function openSheet(destination: Destination | null = null) {
    const { wrapper } = await mountPage(DestinationSheet, {
        props: { open: true, destination },
        stubs: { AsyncCombobox: true, Tooltip: true, TooltipTrigger: true, TooltipContent: true },
    })
    return wrapper
}

function savedBody() {
    return vi.mocked(api).mock.calls.find(([, opts]) => opts?.method === 'POST' || opts?.method === 'PATCH')?.[1]
        ?.body as Record<string, unknown> | undefined
}

// withRetention opens a valid new local destination with retention on and
// the advanced options shown.
async function withRetention(): Promise<Wrapper> {
    const wrapper = await openSheet()
    await wrapper.find('#dest-name').setValue('NAS')
    await wrapper.find('#local-path').setValue('/mnt/backups')
    wrapper.findAllComponents({ name: 'AsyncCombobox' })[0]!.vm.$emit('update:model-value', 'a1')
    // Toggles in template order: append-only, enable retention.
    wrapper.findAllComponents({ name: 'Switch' })[1]!.vm.$emit('update:modelValue', true)
    await wrapper.vm.$nextTick()
    await wrapper.find('[data-testid="retention-options-toggle"]').trigger('click')
    return wrapper
}

const destination = {
    id: 'd1', name: 'NAS', type: 'local', enabled: true, config: JSON.stringify({ path: '/mnt/backups' }),
    append_only: false, retention_enabled: true, retention_agent_id: 'a1', retention_schedule: '0 2 * * *',
    retention_last: 0, retention_hourly: 0, retention_daily: 7, retention_weekly: 0, retention_monthly: 0, retention_yearly: 0,
    retention_needs_review: false,
    retention_within: '', retention_within_hourly: '', retention_within_daily: '', retention_within_weekly: '',
    retention_within_monthly: '', retention_within_yearly: '', retention_keep_tags: ['keep'],
    prune_schedule: '0 4 * * 0', prune_max_unused: '10%', retention_options_available: true,
    check_enabled: true, check_schedule: '0 3 * * 0', check_mode: 'subset', check_subset_percent: 5,
} as unknown as Destination

describe('DestinationSheet retention options', () => {
    beforeEach(() => {
        vi.mocked(api).mockReset().mockResolvedValue({ data: { id: 'new' } })
    })

    it('is collapsed and sends the defaults when untouched', async () => {
        const wrapper = await openSheet()
        await wrapper.find('#dest-name').setValue('NAS')
        await wrapper.find('#local-path').setValue('/mnt/backups')
        wrapper.findAllComponents({ name: 'AsyncCombobox' })[0]!.vm.$emit('update:model-value', 'a1')
        wrapper.findAllComponents({ name: 'Switch' })[1]!.vm.$emit('update:modelValue', true)
        await wrapper.vm.$nextTick()
        expect(wrapper.find('#ret-within').exists()).toBe(false)
        await submitForm(wrapper)

        expect(savedBody()).toMatchObject({
            retention_within: '', retention_within_daily: '', retention_keep_tags: [],
            prune_schedule: '', prune_max_unused: '',
        })
    })

    it('sends keep-within, keep tags and a separate prune schedule', async () => {
        const wrapper = await withRetention()
        await wrapper.find('#ret-within-daily').setValue('30d')
        await wrapper.find('#ret-keep-tags').setValue('keep, audit')
        // The only toggle of the options section: prune on its own schedule.
        wrapper.findComponent({ name: 'DestinationRetentionOptions' }).findComponent({ name: 'Switch' })
            .vm.$emit('update:modelValue', true)
        await wrapper.vm.$nextTick()
        await wrapper.find('#prune-schedule').setValue('0 5 * * 6')
        await wrapper.find('#prune-max-unused').setValue('unlimited')
        await submitForm(wrapper)

        expect(savedBody()).toMatchObject({
            retention_within_daily: '30d', retention_keep_tags: ['keep', 'audit'],
            prune_schedule: '0 5 * * 6', prune_max_unused: 'unlimited',
        })
    })

    it('accepts a keep-within rule instead of a keep count', async () => {
        const wrapper = await withRetention()
        for (const id of ['ret-last', 'ret-hourly', 'ret-daily', 'ret-weekly', 'ret-monthly', 'ret-yearly']) {
            await wrapper.find(`#${id}`).setValue('0')
        }
        await wrapper.find('#ret-within').setValue('14d')
        await submitForm(wrapper)

        expect(wrapper.text()).not.toContain('Set at least one keep value above 0.')
        expect(savedBody()).toMatchObject({ retention_within: '14d', retention_daily: 0 })
    })

    it('shows invalid values and sends nothing', async () => {
        const wrapper = await withRetention()
        await wrapper.find('#ret-within-weekly').setValue('3 weeks')
        await wrapper.find('#ret-keep-tags').setValue('a;b')
        await wrapper.find('#prune-max-unused').setValue('half')
        await submitForm(wrapper)

        expect(wrapper.text()).toContain('Use years, months, days and hours, such as 30d or 1y6m.')
        expect(wrapper.text()).toContain('Tags are letters, digits and')
        expect(wrapper.text()).toContain('Use a percentage such as 5%, a size such as 10G, or unlimited.')
        expect(savedBody()).toBeUndefined()
    })

    it('opens with the stored options and keeps them on save', async () => {
        const wrapper = await openSheet(destination)
        expect(wrapper.find('#ret-keep-tags').exists()).toBe(true)
        expect((wrapper.find('#prune-schedule').element as HTMLInputElement).value).toBe('0 4 * * 0')
        await submitForm(wrapper)

        expect(savedBody()).toMatchObject({
            retention_keep_tags: ['keep'], prune_schedule: '0 4 * * 0', prune_max_unused: '10%',
        })
    })

    // The options unmount with the retention settings. Their values must
    // survive, or the save fails on fields nobody can see.
    async function setRetention(wrapper: Wrapper, on: boolean) {
        const toggle = wrapper.findAllComponents({ name: 'Switch' }).find((s) =>
            s.find('button').element.parentElement?.textContent?.includes('Enable retention'))
        expect(toggle).toBeDefined()
        toggle!.vm.$emit('update:modelValue', on)
        await wrapper.vm.$nextTick()
    }

    it('turns retention off on a destination with stored options', async () => {
        const wrapper = await openSheet(destination)
        expect(wrapper.find('[data-testid="retention-options"]').exists()).toBe(true)
        await setRetention(wrapper, false)
        expect(wrapper.find('[data-testid="retention-options"]').exists()).toBe(false)
        await submitForm(wrapper)

        expect(savedBody()).toMatchObject({
            retention_enabled: false,
            retention_keep_tags: ['keep'], prune_schedule: '0 4 * * 0', prune_max_unused: '10%',
        })
    })

    it('keeps the options when retention is turned off and on again', async () => {
        const wrapper = await openSheet(destination)
        await setRetention(wrapper, false)
        await setRetention(wrapper, true)
        expect((wrapper.find('#ret-keep-tags').element as HTMLInputElement).value).toBe('keep')
        expect((wrapper.find('#prune-max-unused').element as HTMLInputElement).value).toBe('10%')
        await submitForm(wrapper)

        expect(savedBody()).toMatchObject({ retention_enabled: true, retention_keep_tags: ['keep'] })
    })

    it('does not check hidden options while retention is off', async () => {
        const wrapper = await withRetention()
        await wrapper.find('#ret-within-weekly').setValue('3 weeks')
        await setRetention(wrapper, false)
        await submitForm(wrapper)

        expect(savedBody()).toMatchObject({ retention_enabled: false })
    })

    it('warns when the maintenance agent is too old for the stored options', async () => {
        const wrapper = await openSheet({ ...destination, retention_options_available: false } as Destination)
        expect(wrapper.find('[data-testid="retention-options-older-agent"]').exists()).toBe(true)
    })
})
