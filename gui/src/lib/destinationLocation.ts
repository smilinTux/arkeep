/**
 * destinationLocation says where a destination stores its repository, in one
 * line a user recognises ("/mnt/backup", "s3.example.com/bucket/prefix",
 * "backup@host:22/srv/restic"), from its non-secret configuration. A user and
 * password embedded in a URL are dropped: the line is shown to every role.
 */
import type { Destination } from '@/types'

type Config = Record<string, string | undefined>

function parseConfig(raw: string | undefined): Config {
    if (!raw) return {}
    try {
        const parsed: unknown = JSON.parse(raw)
        return parsed && typeof parsed === 'object' ? (parsed as Config) : {}
    } catch {
        return {}
    }
}

/** A URL without its user and password, unchanged when it does not parse. */
export function withoutCredentials(url: string): string {
    return url.replace(/\/\/[^/@\s]*@/, '//')
}

function join(...parts: (string | undefined)[]): string {
    return parts
        .filter((p): p is string => !!p)
        .map((p, i) => (i === 0 ? p.replace(/\/+$/, '') : p.replace(/^\/+|\/+$/g, '')))
        .filter(Boolean)
        .join('/')
}

export function destinationLocation(d: Pick<Destination, 'type' | 'config'>): string {
    const c = parseConfig(d.config)
    switch (d.type) {
        case 'local':
            return c.path ?? ''
        case 's3':
            return join(c.endpoint?.replace(/^https?:\/\//, ''), c.bucket, c.prefix)
        case 'sftp': {
            const host = c.host ? `${c.user ? `${c.user}@` : ''}${c.host}${c.port ? `:${c.port}` : ''}` : ''
            return host && c.path ? `${host}:${c.path}` : host || (c.path ?? '')
        }
        case 'rest':
            return c.url ? withoutCredentials(c.url) : ''
        case 'rclone':
            return c.remote ? `${c.remote}:${c.path ?? ''}` : (c.path ?? '')
        default:
            return ''
    }
}

/** The S3 region, when the destination names one. */
export function destinationRegion(d: Pick<Destination, 'type' | 'config'>): string {
    return d.type === 's3' ? (parseConfig(d.config).region ?? '') : ''
}
