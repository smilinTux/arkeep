import { describe, expect, it } from 'vitest'
import { hookName, parseSources, parseStringList } from './tabs'

describe('policy detail parsing', () => {
    it('reads sources from their JSON string', () => {
        expect(parseSources('[{"type":"directory","path":"/data"}]')).toEqual([{ type: 'directory', path: '/data' }])
        expect(parseSources('nope')).toEqual([])
        expect(parseSources('')).toEqual([])
    })

    it('reads exclude patterns and drops empty ones', () => {
        expect(parseStringList('["*.tmp","",".cache"]')).toEqual(['*.tmp', '.cache'])
        expect(parseStringList('{}')).toEqual([])
    })

    it('names a hook, without its command', () => {
        expect(hookName('{"name":"stop-db","command":"systemctl"}')).toBe('stop-db')
        expect(hookName('{"name":"","command":"systemctl"}')).toBe('')
        expect(hookName('')).toBeNull()
    })
})
