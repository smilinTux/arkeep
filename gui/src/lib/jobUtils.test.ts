import { afterEach, describe, expect, it } from 'vitest'
import { i18n } from '@/i18n'
import { checkPercent, checkPhaseLabel, destinationFailureSummary, destinationNames, isPartial, jobBadge, progressPercent, withDestinationNames } from './jobUtils'

describe('progressPercent', () => {
    it('converts restic fraction to a percentage', () => {
        expect(progressPercent(0)).toBe(0)
        expect(progressPercent(0.5)).toBe(50)
        expect(progressPercent(1)).toBe(100)
    })

    it('caps at 100 when restic reads more than it scanned (#494)', () => {
        expect(progressPercent(1.48)).toBe(100)
    })

    it('treats negative or non-finite values as 0', () => {
        expect(progressPercent(-0.1)).toBe(0)
        expect(progressPercent(Number.NaN)).toBe(0)
        expect(progressPercent(undefined)).toBe(0)
    })
})

describe('checkPhaseLabel', () => {
    it('names each phase of restic check (#550)', () => {
        expect(checkPhaseLabel('index')).toBe('Loading indexes')
        expect(checkPhaseLabel('packs')).toBe('Checking pack files')
        expect(checkPhaseLabel('structure')).toBe('Checking snapshots, trees and blobs')
        expect(checkPhaseLabel('data')).toBe('Reading pack data')
    })

    it('falls back to a generic label for an unknown phase', () => {
        expect(checkPhaseLabel('later')).toBe('Checking repository')
    })

    describe('in Chinese', () => {
        afterEach(() => {
            i18n.global.locale.value = 'en'
        })

        it('translates the phases', () => {
            i18n.global.locale.value = 'zh-CN'
            expect(checkPhaseLabel('data')).toBe('正在读取 pack 数据')
            expect(checkPhaseLabel('later')).toBe('正在检查仓库')
        })
    })
})

describe('checkPercent', () => {
    it('is the share of the counted items done', () => {
        expect(checkPercent(17, 49)).toBeCloseTo(34.69, 2)
        expect(checkPercent(49, 49)).toBe(100)
    })

    it('is 0 when restic does not know the total', () => {
        expect(checkPercent(12, 0)).toBe(0)
    })

    it('caps at 100', () => {
        expect(checkPercent(50, 49)).toBe(100)
    })
})

describe('withDestinationNames', () => {
    const id = '3f2a9c1e-0b7d-4e21-9a55-6c1d2e3f4a5b'
    const job = {
        destinations: [{ destination_id: id, destination_name: 'usb-disk' }],
        command_sources: [{ destination_id: 'd2', destination_name: 's3-archive' }],
    } as Parameters<typeof destinationNames>[0]

    it('names the destinations of a job in its log lines', () => {
        const names = destinationNames(job)
        expect(withDestinationNames(`backup to destination ${id} failed: exit status 1`, names))
            .toBe('backup to destination usb-disk failed: exit status 1')
        expect(withDestinationNames('removed 2 stale snapshot record(s) for destination d2', names))
            .toBe('removed 2 stale snapshot record(s) for destination s3-archive')
    })

    it('leaves unknown IDs and other text as they are', () => {
        expect(withDestinationNames('integrity check of destination x9 passed', destinationNames(job)))
            .toBe('integrity check of destination x9 passed')
        expect(withDestinationNames(`destination ${id}`, destinationNames(null))).toBe(`destination ${id}`)
    })
})

describe('partial success', () => {
  const partial = { status: 'failed', partial: true, destination_results: { total: 2, succeeded: 1, failed: 1 } }

  it('is a failed job with the partial flag, never another status', () => {
    expect(isPartial(partial)).toBe(true)
    expect(isPartial({ ...partial, status: 'succeeded' })).toBe(false)
    expect(isPartial({ status: 'failed' })).toBe(false)
  })

  it('shows as a "Partial" warning badge with the failed count as tooltip', () => {
    expect(jobBadge(partial)).toMatchObject({ status: 'warning', label: 'Partial', title: '1 of 2 destinations failed', spin: false })
  })

  it('leaves other jobs as their status', () => {
    expect(jobBadge({ status: 'failed', partial: false })).toMatchObject({ status: 'failing', label: 'Failed' })
    expect(jobBadge('failed')).toMatchObject({ status: 'failing', label: 'Failed' })
    expect(jobBadge('failed').title).toBeUndefined()
  })

  it('summarises failed destinations only when some failed', () => {
    expect(destinationFailureSummary(partial)).toBe('1 of 2 destinations failed')
    expect(destinationFailureSummary({ status: 'succeeded', destination_results: { total: 2, succeeded: 2, failed: 0 } })).toBe('')
    expect(destinationFailureSummary({ status: 'failed' })).toBe('')
  })
})
