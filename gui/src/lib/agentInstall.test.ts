import { describe, expect, it } from 'vitest'
import {
    SECRET_MASK,
    SECRET_PLACEHOLDER,
    agentSettings,
    defaultAddresses,
    envFile,
    installSteps,
    maskSecret,
    psQuote,
    releaseTag,
    shQuote,
    type InstallInfo,
    type InstallSettings,
} from './agentInstall'

const info: InstallInfo = {
    server_version: 'v0.13.0',
    public_url: '',
    grpc_host: '',
    grpc_port: '9090',
    grpc_tls: 'auto',
    enrollment: 'shared_secret',
}

const settings: InstallSettings = {
    serverAddr: 'backup.example.com:9090',
    httpAddr: 'https://backup.example.com',
    tls: 'auto',
    secret: SECRET_PLACEHOLDER,
    serverVersion: 'v0.13.0',
    arch: 'amd64',
}

const code = (system: Parameters<typeof installSteps>[0], s: Partial<InstallSettings> = {}) =>
    installSteps(system, { ...settings, ...s }).map((step) => step.code).join('\n')

describe('defaultAddresses', () => {
    const here = { hostname: 'nas.lan', origin: 'http://nas.lan:8080' }

    it('uses the address of the page and the gRPC port', () => {
        expect(defaultAddresses(info, here)).toEqual({ serverAddr: 'nas.lan:9090', httpAddr: 'http://nas.lan:8080' })
    })

    it('prefers the public URL of the server', () => {
        expect(defaultAddresses({ ...info, public_url: 'https://backup.example.com/' }, here))
            .toEqual({ serverAddr: 'backup.example.com:9090', httpAddr: 'https://backup.example.com' })
    })

    it('uses the host gRPC listens on when it names one', () => {
        expect(defaultAddresses({ ...info, grpc_host: '10.1.2.3', grpc_port: '7443' }, here).serverAddr).toBe('10.1.2.3:7443')
    })

    it('brackets an IPv6 host', () => {
        expect(defaultAddresses(info, { hostname: '::1', origin: 'http://[::1]:8080' }).serverAddr).toBe('[::1]:9090')
    })
})

describe('releaseTag', () => {
    it('names the release of a released server', () => {
        expect(releaseTag('v0.13.0')).toBe('v0.13.0')
        expect(releaseTag('0.13.1')).toBe('v0.13.1')
        expect(releaseTag('v1.0.0-rc.1')).toBe('v1.0.0-rc.1')
    })

    it('has none for a development build', () => {
        expect(releaseTag('dev')).toBeNull()
        expect(releaseTag('0.13.0-12-gabc123-dirty')).toBe('v0.13.0-12-gabc123-dirty')
        expect(releaseTag('')).toBeNull()
    })
})

describe('agentSettings', () => {
    it('gives the enrollment URL only with the server CA', () => {
        expect(agentSettings(settings).map(([k]) => k)).toEqual(['ARKEEP_SERVER_ADDR', 'ARKEEP_AGENT_SECRET', 'ARKEEP_SERVER_HTTP_ADDR'])
        expect(agentSettings({ ...settings, tls: 'certificate' }).map(([k]) => k)).toEqual(['ARKEEP_SERVER_ADDR', 'ARKEEP_AGENT_SECRET'])
        expect(agentSettings({ ...settings, tls: 'insecure' })).toContainEqual(['ARKEEP_GRPC_INSECURE', 'true'])
    })
})

describe('envFile', () => {
    it('holds every setting the agent needs', () => {
        const file = envFile(settings)
        expect(file).toContain('ARKEEP_SERVER_ADDR=backup.example.com:9090\n')
        expect(file).toContain(`ARKEEP_AGENT_SECRET=${SECRET_PLACEHOLDER}\n`)
        expect(file).toContain('ARKEEP_SERVER_HTTP_ADDR=https://backup.example.com\n')
        expect(file).not.toContain('ARKEEP_GRPC_TLS_CA')
        expect(envFile({ ...settings, tls: 'certificate' })).toContain('#ARKEEP_GRPC_TLS_CA=')
    })
})

describe('quoting', () => {
    it('quotes for sh only what a shell would read', () => {
        expect(shQuote('backup.example.com:9090')).toBe('backup.example.com:9090')
        expect(shQuote(SECRET_PLACEHOLDER)).toBe(SECRET_PLACEHOLDER)
        expect(shQuote("it's $HOME")).toBe(`'it'\\''s $HOME'`)
    })

    it('quotes for PowerShell', () => {
        expect(psQuote("a'b")).toBe("'a''b'")
    })
})

describe('installSteps', () => {
    it('installs from the apt repository, or one .deb of the chosen architecture', () => {
        const steps = installSteps('debian', { ...settings, arch: 'arm64' })
        expect(steps.map((s) => s.id)).toEqual(['repository', 'package', 'configure'])
        expect(steps[0]!.code).toContain('https://pkg.arkeep.io/apt stable main')
        expect(steps[1]!.code).toContain('https://github.com/arkeep-io/arkeep/releases/download/v0.13.0/arkeep-agent_linux_arm64.deb')
        expect(steps[2]!.code).toContain(`ARKEEP_AGENT_SECRET=${SECRET_PLACEHOLDER}`)
        expect(steps[2]!.code).toContain('sudo systemctl restart arkeep-agent')
    })

    it('installs from the dnf repository', () => {
        expect(code('rhel')).toContain('https://pkg.arkeep.io/rpm/arkeep.repo')
        expect(code('rhel')).toContain('arkeep-agent_linux_amd64.rpm')
    })

    it('takes the latest release on a development server', () => {
        expect(code('linux', { serverVersion: 'dev' })).toContain('/releases/latest/download/arkeep-agent_linux_amd64.tar.gz')
    })

    it('installs the binary with its systemd unit', () => {
        const text = code('linux', { arch: 'arm' })
        expect(text).toContain('arkeep-agent_linux_arm.tar.gz')
        expect(text).toContain('/etc/systemd/system/arkeep-agent.service')
        expect(text).toContain('sudo systemctl enable --now arkeep-agent')
    })

    it('runs the image of the server version in Docker', () => {
        const text = code('docker')
        expect(text).toContain('-e ARKEEP_SERVER_ADDR=backup.example.com:9090')
        expect(text).toContain(`-e ARKEEP_AGENT_SECRET=${SECRET_PLACEHOLDER}`)
        expect(text).toContain('-v /:/hostfs:ro')
        expect(text.trimEnd().endsWith('arkeepio/arkeep-agent:v0.13.0')).toBe(true)
        expect(code('docker', { serverVersion: 'dev' })).toContain('arkeepio/arkeep-agent:latest')
    })

    it('runs the agent at startup on Windows, with its settings as flags', () => {
        const text = code('windows', { tls: 'insecure' })
        expect(text).toContain('arkeep-agent_windows_amd64.zip')
        expect(text).toContain(`--agent-secret ${SECRET_PLACEHOLDER}`)
        expect(text).toContain('--grpc-insecure')
        expect(text).not.toContain('--server-http-addr')
        expect(text).toContain("-User 'SYSTEM'")
    })

    it('downloads the macOS build of the chosen architecture', () => {
        const text = code('macos', { arch: 'arm64' })
        expect(text).toContain('arkeep-agent_darwin_arm64.tar.gz')
        expect(text).toContain('ARKEEP_SERVER_HTTP_ADDR=https://backup.example.com \\')
    })
})

describe('maskSecret', () => {
    it('shows the hidden secret as dots', () => {
        expect(maskSecret(`ARKEEP_AGENT_SECRET=${SECRET_PLACEHOLDER}`)).toBe(`ARKEEP_AGENT_SECRET=${SECRET_MASK}`)
    })
})
