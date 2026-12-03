/**
 * The install commands of the "Add agent" dialog: for each system, what to
 * run on the machine to back up, filled in with this server's addresses and
 * the agent's credential. Pure functions, so the commands are tested as text.
 *
 * Packages come from the project's apt and dnf repository (ADR 0020), files
 * from the GitHub release that matches the server's version (the latest
 * release when the server is a development build), the image from Docker Hub.
 */

export type InstallSystem = 'debian' | 'rhel' | 'linux' | 'docker' | 'windows' | 'macos'

export const INSTALL_SYSTEMS: readonly InstallSystem[] = ['debian', 'rhel', 'linux', 'docker', 'windows', 'macos']

/** The gRPC transport of the server (GET /api/v1/agents/install). */
export type GrpcTLS = 'auto' | 'certificate' | 'insecure'

/** What the server says about itself for new agents. */
export interface InstallInfo {
    server_version: string
    public_url: string
    grpc_host: string
    grpc_port: string
    grpc_tls: GrpcTLS
    /** The kind of credential a new agent enrolls with: "shared_secret" today. */
    enrollment: string
}

/** The credential a new agent enrolls with (POST /api/v1/agents/install/credential). */
export interface EnrollmentCredential {
    kind: string
    value: string
    expires_at: string | null
}

export type Arch = 'amd64' | 'arm64' | 'arm'

/** The architectures each system offers, the most common first; empty when the commands need none. */
export const ARCHES: Record<InstallSystem, readonly Arch[]> = {
    debian: ['amd64', 'arm64', 'arm'],
    rhel: ['amd64', 'arm64', 'arm'],
    linux: ['amd64', 'arm64', 'arm'],
    docker: [],
    windows: [],
    macos: ['arm64', 'amd64'],
}

export interface InstallSettings {
    /** host:port of the server's gRPC endpoint. */
    serverAddr: string
    /** URL of the server's HTTP API, where the agent enrolls. */
    httpAddr: string
    tls: GrpcTLS
    /** The agent secret, or a mask while it is hidden. */
    secret: string
    serverVersion: string
    arch: Arch
}

/** A step of the install: an id (its title in the GUI), the code and its shell. */
export interface InstallStep {
    id: string
    shell: 'sh' | 'powershell'
    code: string
}

export const RELEASES_URL = 'https://github.com/arkeep-io/arkeep/releases'
export const PACKAGES_URL = 'https://pkg.arkeep.io'
export const AGENT_IMAGE = 'arkeepio/arkeep-agent'
export const DOCS_URL = 'https://arkeep.io/docs/installation/agent-systemd/'

/**
 * Stands for the secret in commands while it is hidden: plain characters, so
 * quoting leaves it alone, replaced by dots for display.
 */
export const SECRET_PLACEHOLDER = '__ARKEEP_AGENT_SECRET__'
export const SECRET_MASK = '•'.repeat(16)

/** Text with the hidden secret shown as dots. */
export function maskSecret(text: string): string {
    return text.replaceAll(SECRET_PLACEHOLDER, SECRET_MASK)
}

/**
 * The addresses a new agent should use: the server's public URL when it has
 * one, else the address this page is served from; the gRPC port of the server
 * on the same host, unless it listens on a named host.
 */
export function defaultAddresses(info: InstallInfo, here: { hostname: string; origin: string }): { serverAddr: string; httpAddr: string } {
    let host = here.hostname
    let httpAddr = here.origin
    if (info.public_url) {
        try {
            const url = new URL(info.public_url)
            host = url.hostname
            httpAddr = url.origin
        } catch {
            // A malformed base URL: keep this page's address.
        }
    }
    if (info.grpc_host) host = info.grpc_host
    // An IPv6 literal needs brackets before its port.
    const hostPart = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host
    return { serverAddr: `${hostPart}:${info.grpc_port || '9090'}`, httpAddr }
}

/** The release tag matching the server, or null for a development build. */
export function releaseTag(serverVersion: string): string | null {
    const m = /^v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)$/.exec(serverVersion.trim())
    return m ? `v${m[1]}` : null
}

function downloadURL(serverVersion: string, file: string): string {
    const tag = releaseTag(serverVersion)
    return tag ? `${RELEASES_URL}/download/${tag}/${file}` : `${RELEASES_URL}/latest/download/${file}`
}

/** The agent settings, in order, as name and value. */
export function agentSettings(s: InstallSettings): [string, string][] {
    const out: [string, string][] = [
        ['ARKEEP_SERVER_ADDR', s.serverAddr],
        ['ARKEEP_AGENT_SECRET', s.secret],
    ]
    // The agent enrolls over HTTP for its certificate only with the server's
    // own CA; it would guess http://<host>:8080, which a proxy breaks.
    if (s.tls === 'auto') out.push(['ARKEEP_SERVER_HTTP_ADDR', s.httpAddr])
    if (s.tls === 'insecure') out.push(['ARKEEP_GRPC_INSECURE', 'true'])
    return out
}

/** The agent's environment file (/etc/arkeep/agent.env), ready to save. */
export function envFile(s: InstallSettings): string {
    const lines = [
        '# Arkeep agent settings. Keep this file readable by root only (0600).',
        '# Every setting: https://arkeep.io/docs/reference/agent-config/',
        ...agentSettings(s).map(([k, v]) => `${k}=${v}`),
    ]
    if (s.tls === 'certificate') lines.push('# Only when the server certificate comes from a private CA:', '#ARKEEP_GRPC_TLS_CA=/etc/arkeep/ca.crt')
    lines.push('# Name of the agent in Arkeep (default: the hostname):', '#ARKEEP_AGENT_HOSTNAME=')
    return lines.join('\n') + '\n'
}

/** A word for sh, quoted when it holds anything a shell would read. */
export function shQuote(v: string): string {
    return /^[A-Za-z0-9_@%+=:,./-]+$/.test(v) ? v : `'${v.replaceAll("'", `'\\''`)}'`
}

/** A PowerShell string literal. */
export function psQuote(v: string): string {
    return `'${v.replaceAll("'", "''")}'`
}

const writeEnvFile = (s: InstallSettings) =>
    [
        'sudo install -d -m 0755 /etc/arkeep',
        "sudo tee /etc/arkeep/agent.env > /dev/null <<'EOF'",
        envFile(s).trimEnd(),
        'EOF',
        'sudo chmod 600 /etc/arkeep/agent.env',
    ].join('\n')

/** The steps to install and start the agent on a system. */
export function installSteps(system: InstallSystem, s: InstallSettings): InstallStep[] {
    const linuxFile = (ext: string) => `arkeep-agent_linux_${s.arch}.${ext}`
    switch (system) {
        case 'debian':
            return [
                {
                    id: 'repository',
                    shell: 'sh',
                    code: [
                        'sudo install -d -m 0755 /etc/apt/keyrings',
                        `curl -fsSL ${PACKAGES_URL}/gpg.key | sudo tee /etc/apt/keyrings/arkeep.asc > /dev/null`,
                        `echo "deb [signed-by=/etc/apt/keyrings/arkeep.asc] ${PACKAGES_URL}/apt stable main" | sudo tee /etc/apt/sources.list.d/arkeep.list > /dev/null`,
                        'sudo apt-get update && sudo apt-get install -y arkeep-agent',
                    ].join('\n'),
                },
                {
                    id: 'package',
                    shell: 'sh',
                    code: [
                        `curl -fsSLO ${downloadURL(s.serverVersion, linuxFile('deb'))}`,
                        `sudo apt-get install -y ./${linuxFile('deb')}`,
                    ].join('\n'),
                },
                { id: 'configure', shell: 'sh', code: `${writeEnvFile(s)}\nsudo systemctl restart arkeep-agent` },
            ]
        case 'rhel':
            return [
                {
                    id: 'repository',
                    shell: 'sh',
                    code: [
                        `sudo curl -fsSL -o /etc/yum.repos.d/arkeep.repo ${PACKAGES_URL}/rpm/arkeep.repo`,
                        'sudo dnf install -y arkeep-agent',
                    ].join('\n'),
                },
                {
                    id: 'package',
                    shell: 'sh',
                    code: `sudo dnf install -y ${downloadURL(s.serverVersion, linuxFile('rpm'))}`,
                },
                { id: 'configure', shell: 'sh', code: `${writeEnvFile(s)}\nsudo systemctl restart arkeep-agent` },
            ]
        case 'linux':
            return [
                {
                    id: 'download',
                    shell: 'sh',
                    code: [
                        `curl -fsSL ${downloadURL(s.serverVersion, linuxFile('tar.gz'))} | tar -xz`,
                        'sudo install -m 0755 arkeep-agent /usr/local/bin/arkeep-agent',
                        'sudo install -m 0644 deploy/systemd/arkeep-agent.service /etc/systemd/system/arkeep-agent.service',
                    ].join('\n'),
                },
                {
                    id: 'configure',
                    shell: 'sh',
                    code: `${writeEnvFile(s)}\nsudo systemctl daemon-reload\nsudo systemctl enable --now arkeep-agent`,
                },
            ]
        case 'docker': {
            const tag = releaseTag(s.serverVersion) ?? 'latest'
            return [
                {
                    id: 'run',
                    shell: 'sh',
                    code: [
                        'docker run -d --name arkeep-agent --restart unless-stopped \\',
                        ...agentSettings(s).map(([k, v]) => `  -e ${k}=${shQuote(v)} \\`),
                        '  -e ARKEEP_STATE_DIR=/var/lib/arkeep-agent \\',
                        '  -v arkeep-agent-data:/var/lib/arkeep-agent \\',
                        '  -v /:/hostfs:ro \\',
                        '  -v /var/run/docker.sock:/var/run/docker.sock \\',
                        '  -v /var/lib/docker/volumes:/var/lib/docker/volumes:ro \\',
                        `  ${AGENT_IMAGE}:${tag}`,
                    ].join('\n'),
                },
            ]
        }
        case 'windows': {
            // The agent is not a Windows service: a startup task runs it as
            // SYSTEM. Its settings are flags, which the task keeps for it.
            const flags: string[] = [`--server-addr ${s.serverAddr}`, `--agent-secret ${s.secret}`]
            if (s.tls === 'auto') flags.push(`--server-http-addr ${s.httpAddr}`)
            if (s.tls === 'insecure') flags.push('--grpc-insecure')
            flags.push('--state-dir "C:\\ProgramData\\Arkeep"')
            return [
                {
                    id: 'download',
                    shell: 'powershell',
                    code: [
                        `Invoke-WebRequest ${downloadURL(s.serverVersion, 'arkeep-agent_windows_amd64.zip')} -OutFile "$env:TEMP\\arkeep-agent.zip"`,
                        'Expand-Archive "$env:TEMP\\arkeep-agent.zip" -DestinationPath "$env:ProgramFiles\\Arkeep" -Force',
                    ].join('\n'),
                },
                {
                    id: 'startupTask',
                    shell: 'powershell',
                    code: [
                        `$action = New-ScheduledTaskAction -Execute "$env:ProgramFiles\\Arkeep\\arkeep-agent.exe" -Argument ${psQuote(flags.join(' '))}`,
                        "Register-ScheduledTask -TaskName 'Arkeep agent' -Action $action -Trigger (New-ScheduledTaskTrigger -AtStartup) -User 'SYSTEM' -RunLevel Highest -Force",
                        "Start-ScheduledTask -TaskName 'Arkeep agent'",
                    ].join('\n'),
                },
            ]
        }
        case 'macos':
            return [
                {
                    id: 'download',
                    shell: 'sh',
                    code: [
                        `curl -fsSL ${downloadURL(s.serverVersion, `arkeep-agent_darwin_${s.arch}.tar.gz`)} | tar -xz`,
                        'sudo install -m 0755 arkeep-agent /usr/local/bin/arkeep-agent',
                    ].join('\n'),
                },
                {
                    id: 'start',
                    shell: 'sh',
                    code: [
                        ...agentSettings(s).map(([k, v]) => `${k}=${shQuote(v)} \\`),
                        'arkeep-agent --state-dir ~/.arkeep',
                    ].join('\n'),
                },
            ]
    }
}
