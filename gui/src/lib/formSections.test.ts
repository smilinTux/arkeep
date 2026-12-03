import { describe, expect, it } from 'vitest'
import { fieldRoot, invalidSections, sectionMessages } from './formSections'

const SECTION: Record<string, string> = { name: 'basics', sources: 'sources', hook_pre: 'advanced' }
const sectionOf = (field: string) => SECTION[fieldRoot(field)]

describe('invalidSections', () => {
    it('lists the sections with an error in form order', () => {
        const errors = { 'hook_pre.timeout_secs': 'Too long', name: 'Name is required', 'sources[0].path': 'Path is required' }
        expect(invalidSections(errors, sectionOf, ['basics', 'sources', 'schedule', 'advanced'])).toEqual(['basics', 'sources', 'advanced'])
    })

    it('ignores cleared errors and fields outside any section', () => {
        expect(invalidSections({ name: undefined, other: 'x' }, sectionOf, ['basics'])).toEqual([])
    })
})

describe('sectionMessages', () => {
    it('groups distinct messages by section, fields outside any section under ""', () => {
        const errors = {
            name: 'Name is required',
            'sources[0].path': 'Path is required',
            'sources[1].path': 'Path is required',
            other: 'Expected string, received undefined',
            hook_pre: undefined,
        }
        expect(Object.fromEntries(sectionMessages(errors, sectionOf))).toEqual({
            basics: ['Name is required'],
            sources: ['Path is required'],
            '': ['Expected string, received undefined'],
        })
    })
})

describe('fieldRoot', () => {
    it.each([
        ['name', 'name'],
        ['sources[2].label', 'sources'],
        ['hook_post.args', 'hook_post'],
    ])('%s is under %s', (field, root) => {
        expect(fieldRoot(field)).toBe(root)
    })
})
