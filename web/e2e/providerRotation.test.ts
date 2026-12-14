// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { afterAll, beforeAll, expect, test } from 'bun:test'
import { startDashboard, type Dashboard } from './harness'

let app: Dashboard
beforeAll(async () => {
  app = await startDashboard(20485)
}, 60_000)
afterAll(async () => { await app?.stop() })

async function openConnections(path: string, sticky: number | null) {
  const { page, baseURL } = app
  await page.goto(baseURL + '/dashboard/' + path)
  // The initial switch is disabled until the provider's settings arrive.
  const toggle = page.getByRole('switch', { name: 'Toggle Round Robin' }).and(page.locator(':enabled'))
  await toggle.waitFor()
  expect(await toggle.isChecked()).toBe(sticky !== null)
  if (sticky !== null) expect(await page.getByRole('spinbutton').inputValue()).toBe(String(sticky))
  return toggle
}

async function savedStrategy(id: string, click: () => Promise<void>) {
  const response = app.page.waitForResponse(r => r.url().endsWith('/api/settings') && r.request().method() === 'PATCH')
  await click()
  const saved = await response
  expect(saved.ok()).toBe(true)
  expect(Object.keys(saved.request().postDataJSON().providerStrategies)).toEqual([id])
  return (await saved.json()).providerStrategies[id]
}

test('Connections saves by provider ID and restores the effective choice on re-entry', async () => {
  const { page, baseURL } = app
  const node = await page.request.post(baseURL + '/api/provider-nodes', {
    data: {
      name: 'Rotation', prefix: 'rr', urlSuffix: 'rotation', type: 'openai-compatible',
      apiType: 'chat', baseUrl: 'https://api.example.com/v1',
    },
  })
  expect(node.ok()).toBe(true)
  const custom = (await node.json()).node.id
  const media = 'media-providers/embedding/openai'
  const deepseek = 'providers/deepseek'
  await openConnections(media, 5)
  await openConnections('providers/' + custom, 5)
  const first = await openConnections(deepseek, 5)
  const firstSaved = await savedStrategy('deepseek', () => first.click())
  expect(firstSaved).toMatchObject({ fallbackStrategy: 'fill-first' })
  await openConnections(deepseek, null)
  const other = await openConnections('providers/' + custom, 5)
  const customSaved = await savedStrategy(custom, () => other.click())
  expect(customSaved).toMatchObject({ fallbackStrategy: 'fill-first' })
  const off = await openConnections('providers/' + custom, null)
  expect(await savedStrategy(custom, () => off.click())).toMatchObject({ fallbackStrategy: 'round-robin', stickyLimit: 5 })
  await page.getByRole('button', { name: /Back to Providers/ }).click()
  await page.getByRole('heading', { name: 'Rotation', exact: true }).click()
  await off.waitFor()
  expect(await off.isChecked()).toBe(true)
  await openConnections('providers/' + custom, 5)
  await openConnections(deepseek, null)
  const embedding = await openConnections(media, 5)
  const mediaSaved = await savedStrategy('openai', () => embedding.click())
  expect(mediaSaved).toMatchObject({ fallbackStrategy: 'fill-first' })
  await openConnections(media, null)
  await openConnections('providers/' + custom, 5)
  const reenabled = await openConnections(deepseek, null)
  expect(await savedStrategy('deepseek', () => reenabled.click())).toMatchObject({
    fallbackStrategy: 'round-robin', stickyLimit: 5, stickyRoundRobinLimit: 5,
  })
  // A default-ON switch alone cannot prove that the explicit choice survived.
  const profile = await page.request.patch(baseURL + '/api/settings', { data: {
    fallbackStrategy: 'fill-first',
    providerStrategies: { groq: { fallbackStrategy: 'random' } },
  } })
  expect(profile.ok()).toBe(true)
  await app.restart()
  await page.reload()
  const restored = await page.request.get(baseURL + '/api/settings')
  expect((await restored.json()).providerStrategies).toMatchObject({
    deepseek: { fallbackStrategy: 'round-robin', stickyLimit: 5 },
    [custom]: { fallbackStrategy: 'round-robin', stickyLimit: 5 },
    openai: { fallbackStrategy: 'fill-first' },
    groq: { fallbackStrategy: 'random' },
  })
  await openConnections(deepseek, 5)
  await openConnections('providers/' + custom, 5)
  await openConnections(media, null)
  await openConnections('providers/groq', null)
}, 45_000)

test('Connections inherits missing fields independently and respects legacy account rotation', async () => {
  const { page, baseURL } = app
  const response = await page.request.patch(baseURL + '/api/settings', { data: {
    fallbackStrategy: 'fill-first', stickyRoundRobinLimit: 8,
    providerStrategies: {
      groq: { fallbackStrategy: null, rotateStrategy: 'round-robin' },
      deepseek: null, ds: { fallbackStrategy: 'round-robin', stickyRoundRobinLimit: 3 },
    },
  } })
  expect(response.ok()).toBe(true)
  await openConnections('providers/groq', 8)
  const toggle = await openConnections('providers/mistral', null)
  expect((await savedStrategy('mistral', () => toggle.click())).stickyRoundRobinLimit).toBe(8)
  await openConnections('providers/mistral', 8)
  await openConnections('providers/deepseek', 3)
}, 30_000)

test('a custom provider resumes its five-request window across a gateway restart', async () => {
  const { page, baseURL } = app
  const seen: string[] = []
  const upstream = Bun.serve({
    hostname: '127.0.0.1', port: 0,
    async fetch(request) {
      if (new URL(request.url).pathname !== '/v1/chat/completions') return new Response(null, { status: 404 })
      const { model } = await request.json()
      seen.push(model + ' ' + request.headers.get('authorization'))
      return Response.json({ id: 'demo', object: 'chat.completion', model,
        choices: [{ index: 0, message: { role: 'assistant', content: 'ok' }, finish_reason: 'stop' }] })
    },
  })
  try {
    const node = await page.request.post(baseURL + '/api/provider-nodes', { data: {
      name: 'Resume', prefix: 'rrresume', urlSuffix: 'rrresume', type: 'openai-compatible',
      apiType: 'chat', baseUrl: upstream.url.origin + '/v1',
    } })
    expect(node.ok()).toBe(true)
    const provider = (await node.json()).node.id
    for (const name of ['a', 'b']) {
      const added = await page.request.post(baseURL + '/api/connections', { data: {
        provider, name, apiKey: 'test-' + name, priority: name === 'a' ? 1 : 2,
      } })
      expect(added.ok()).toBe(true)
    }
    const key = await page.request.post(baseURL + '/api/keys', { data: { name: 'Rotation test' } })
    expect(key.ok()).toBe(true)
    const headers = { Authorization: 'Bearer ' + (await key.json()).key }
    const profile = await page.request.patch(baseURL + '/api/settings', { data: {
      fallbackStrategy: 'fill-first', stickyRoundRobinLimit: 5, allowPrivateProviderURLs: true,
    } })
    expect(profile.ok()).toBe(true)
    // The gateway reads the loopback opt-in at startup. This database is
    // private to the test suite and the upstream only listens on localhost.
    await app.restart()
    const toggle = await openConnections('providers/' + provider, null)
    expect(await savedStrategy(provider, () => toggle.click())).toMatchObject({ fallbackStrategy: 'round-robin', stickyLimit: 5 })
    for (let i = 0; i < 11; i++) {
      if (i === 3) await app.restart()
      const response = await page.request.post(baseURL + '/v1/chat/completions', {
        headers, data: { model: 'rrresume/demo', messages: [{ role: 'user', content: 'turn ' + i }] },
      })
      expect(response.status(), await response.text()).toBe(200)
    }
    expect(seen).toEqual(Array.from('aaaaabbbbba', id => 'demo Bearer test-' + id))
  } finally {
    await upstream.stop(true)
  }
}, 45_000)

test('proxy rotation survives reload independently of account rotation', async () => {
  const { page, baseURL } = app
  for (const port of [8011, 8012]) {
    const pool = await page.request.post(baseURL + '/api/proxy-pools', {
      data: { name: 'test-' + port, proxyUrl: 'http://127.0.0.1:' + port },
    })
    expect(pool.ok()).toBe(true)
  }
  await page.goto(baseURL + '/dashboard/providers/opencode')
  for (const [label, value] of [['Random', 'random'], ['Round-robin', 'round-robin'], ['None (single pool)', undefined]] as const) {
    const button = page.getByRole('button', { name: label, exact: true })
    expect((await savedStrategy('opencode', () => button.click()))?.rotateStrategy).toBe(value)
    await app.restart()
    await page.reload()
    await button.and(page.locator(':enabled')).waitFor()
    expect(await page.locator('#free-proxy-pool').isDisabled()).toBe(value !== undefined)
    expect(await button.getAttribute('class')).toContain('bg-primary')
  }
}, 30_000)
