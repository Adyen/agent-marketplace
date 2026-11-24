import { spawn } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { createSharedOriginProxy } from './shared-origin-proxy.mjs'

const repositoryRoot = resolve(dirname(fileURLToPath(import.meta.url)), '../../..')
const proxyPort = Number(process.env.E2E_RESOURCE_MODERATION_PROXY_PORT)
const proxyOrigin = `http://127.0.0.1:${proxyPort}`
const stateDir = mkdtempSync(join(tmpdir(), 'agent-marketplace-resource-moderation-'))
const readyFile = join(stateDir, 'api-origin')
const child = spawn('go', [
  '-C', join(repositoryRoot, 'e2e'),
  'test', '-tags', 'web_e2e', '-run', '^TestMarketplaceResourceModerationBrowserFixture$', '-count=1', '.',
], {
  env: {
    ...process.env,
    CGO_ENABLED: process.env.CGO_ENABLED || '0',
    E2E_RESOURCE_MODERATION_ORIGIN: proxyOrigin,
    E2E_RESOURCE_MODERATION_READY_FILE: readyFile,
  },
  stdio: ['ignore', 'pipe', 'pipe'],
})
child.stdout.pipe(process.stdout)
child.stderr.pipe(process.stderr)

let proxy
let stopping = false
async function stop(code = 0) {
  if (stopping) return
  stopping = true
  if (proxy?.listening) await new Promise(resolve => proxy.close(resolve))
  if (child.exitCode === null && child.signalCode === null) child.kill('SIGTERM')
  await new Promise((resolve) => {
    if (child.exitCode !== null || child.signalCode !== null) return resolve()
    child.once('exit', resolve)
  })
  rmSync(stateDir, { recursive: true, force: true })
  process.exit(code)
}

process.on('SIGINT', () => void stop())
process.on('SIGTERM', () => void stop())
child.once('exit', code => {
  if (!stopping) void stop(code ?? 1)
})

try {
  const deadline = Date.now() + 120_000
  while (!existsSync(readyFile) && Date.now() < deadline) {
    if (child.exitCode !== null || child.signalCode !== null) throw new Error('Marketplace API fixture exited before it became ready.')
    await new Promise(resolve => setTimeout(resolve, 100))
  }
  if (!existsSync(readyFile)) throw new Error('Marketplace API fixture did not become ready within 120 seconds.')
  const apiOrigin = readFileSync(readyFile, 'utf8')
  proxy = createSharedOriginProxy({
    siteOrigin: process.env.E2E_SITE_ORIGIN,
    marketplaceOrigin: process.env.E2E_ROOT_APP_ORIGIN,
    apiOrigin,
  }, {
    'X-E2E-Admin-Subject': 'resource-moderation-admin',
    'X-E2E-Admin-Groups': '[]',
  })
  await new Promise((resolve, reject) => {
    proxy.once('error', reject)
    proxy.listen(proxyPort, '127.0.0.1', resolve)
  })
  console.log(`Marketplace moderation browser fixture ready at ${proxyOrigin}.`)
}
catch (error) {
  console.error(error)
  await stop(1)
}
