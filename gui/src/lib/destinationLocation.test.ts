import { describe, expect, it } from 'vitest'
import { destinationLocation, destinationRegion, withoutCredentials } from './destinationLocation'

const dest = (type: string, config: object | string) =>
    ({ type, config: typeof config === 'string' ? config : JSON.stringify(config) }) as never

describe('destinationLocation', () => {
    it('shows the path of a local destination', () => {
        expect(destinationLocation(dest('local', { path: '/mnt/backup' }))).toBe('/mnt/backup')
    })

    it('joins the endpoint, bucket and prefix of an S3 destination', () => {
        expect(destinationLocation(dest('s3', { endpoint: 'https://s3.example.com/', bucket: 'backups', prefix: '/web/' })))
            .toBe('s3.example.com/backups/web')
        expect(destinationRegion(dest('s3', { region: 'eu-west-1' }))).toBe('eu-west-1')
    })

    it('writes an SFTP destination as user@host:port:path', () => {
        expect(destinationLocation(dest('sftp', { host: 'nas', port: '22', user: 'backup', path: '/srv/restic' })))
            .toBe('backup@nas:22:/srv/restic')
    })

    it('drops credentials embedded in a REST server URL', () => {
        expect(destinationLocation(dest('rest', { url: 'https://user:secret@rest.example.com:8000/repo' })))
            .toBe('https://rest.example.com:8000/repo')
        expect(withoutCredentials('rest:https://a:b@host/x')).not.toContain('a:b')
    })

    it('writes an rclone destination as remote:path', () => {
        expect(destinationLocation(dest('rclone', { remote: 'gdrive', path: 'backups' }))).toBe('gdrive:backups')
    })

    it('copes with a missing or broken configuration', () => {
        expect(destinationLocation(dest('local', ''))).toBe('')
        expect(destinationLocation(dest('local', '{not json'))).toBe('')
    })
})
