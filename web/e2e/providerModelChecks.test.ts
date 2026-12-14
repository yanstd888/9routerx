// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { afterAll, beforeAll, expect, test } from 'bun:test'
import { startDashboard, type Dashboard } from './harness'

let app: Dashboard
beforeAll(async () => {
  app = await startDashboard(20483)
}, 60_000)
afterAll(async () => { await app?.stop() })

async function createNode(suffix: string) {
  const response = await app.page.request.post(app.baseURL + '/api/provider-nodes', {
    data: {
      name: suffix, prefix: suffix, urlSuffix: suffix, type: 'openai-compatible',
      apiType: 'chat', baseUrl: 'https://api.example.com/v1',
    },
  })
  expect(response.ok()).toBe(true)
  return (await response.json()).node.id as string
}

test('Add Model validates limits, publishes the saved flags and resets Thinking', async () => {
  const { page, baseURL } = app
  const provider = await createNode('formtest')
  await page.goto(baseURL + '/dashboard/providers/' + provider)
  const open = page.getByRole('button', { name: /Add Model$/ })
  await open.click()
  const dialog = page.getByRole('dialog')
  const save = dialog.getByRole('button', { name: 'Add Model', exact: true })
  await dialog.getByLabel('Model ID').fill('local-model')
  await dialog.getByRole('switch', { name: 'Vision' }).click()
  await dialog.getByLabel('Thinking').selectOption('openai')
  await dialog.getByLabel('Context window').fill('4096')
  await dialog.getByLabel('Max output').fill('8192')
  expect(await save.isDisabled()).toBe(true)
  await dialog.getByLabel('Max output').fill('1024')
  await save.click()
  await page.getByText('formtest/local-model', { exact: true }).waitFor()
  const { models } = await (await page.request.get(baseURL + '/api/models/custom')).json()
  expect(models).toContainEqual(expect.objectContaining({
    providerAlias: provider, id: 'local-model', thinkingFormat: 'openai',
    caps: expect.objectContaining({ vision: true }), contextWindow: 4096, maxOutput: 1024,
  }))
  const vision = await page.getByTitle('Models that accept image input').isVisible()
  await open.click()
  expect({ vision, thinking: await dialog.getByLabel('Thinking').inputValue() }).toEqual({ vision: true, thinking: '' })
  await dialog.getByLabel('Model ID').fill('pasted-a pasted-b')
  await dialog.getByRole('switch', { name: 'Reasoning' }).click()
  await dialog.getByRole('switch', { name: 'Jailbreak' }).click()
  await dialog.getByLabel('Thinking').selectOption('none')
  await dialog.getByLabel('Context window').fill('8192')
  await dialog.getByLabel('Max output').fill('2048')
  await dialog.getByRole('button', { name: 'Add 2 Models' }).click()
  await page.getByText('formtest/pasted-b', { exact: true }).waitFor()
  const batch = await (await page.request.get(baseURL + '/api/models/custom')).json()
  for (const id of ['pasted-a', 'pasted-b']) {
    expect(batch.models).toContainEqual(expect.objectContaining({
      providerAlias: provider, id, thinkingFormat: 'none', contextWindow: 8192, maxOutput: 2048,
      caps: expect.objectContaining({ vision: false, reasoning: true, jailbreak: true }),
    }))
  }
  await page.keyboard.press('Escape')
}, 30_000)

test('Check All respects node limits and only confirmed failures are disabled, reversibly', async () => {
  const { page, baseURL } = app
  const provider = await createNode('checktest')
  const models = ['a-dead', 'b-live', 'c-cooling', 'd-unverified', 'e-offline']
  const saved = await page.request.post(baseURL + '/api/models/custom', { data: { providerAlias: provider, models } })
  expect(saved.ok()).toBe(true)
  const limits = await page.request.put(baseURL + '/api/provider-nodes/' + provider + '/limits', { data: { concurrency: 1 } })
  expect(limits.ok()).toBe(true)
  const probes: string[] = []
  const pending = Promise.withResolvers<void>()
  const changes: Array<{ provider: string; models: string[]; dryRun: boolean }> = []
  page.on('request', (req) => {
    if (req.url().endsWith('/api/models/auto-disable')) changes.push(req.postDataJSON())
  })
  await page.route('**/api/models/test', async (route) => {
    const { model } = route.request().postDataJSON()
    probes.push(model)
    if (model.endsWith('/a-dead')) return route.fulfill({ json: { ok: false, error: 'Model retired' } })
    await pending.promise
    if (model.endsWith('/c-cooling')) return route.fulfill({ json: { ok: false, blocked: true, error: 'Cooling down' } })
    if (model.endsWith('/d-unverified')) return route.fulfill({ json: { ok: false, note: 'Not tested' } })
    if (model.endsWith('/e-offline')) return route.fulfill({ status: 503, json: { error: 'Dashboard offline' } })
    await route.fulfill({ json: { ok: true, latencyMs: 37 } })
  })
  await page.goto(baseURL + '/dashboard/providers/' + provider)
  const check = page.getByRole('button', { name: /Check All Models \(5\)/ })
  const disable = page.getByRole('button', { name: /Disable dead models/i })
  const disabledIds = async () => (await (await page.request.get(baseURL + '/api/models/disabled')).json())[provider] ?? []
  const search = page.getByPlaceholder(/Search models/)
  await search.fill('b-live')
  expect(await disable.isDisabled()).toBe(true)
  try {
    const second = page.waitForRequest((req) => req.url().endsWith('/api/models/test') && req.postDataJSON().model.endsWith('/b-live'))
    await check.click()
    await second
    await page.getByText(/Checking 1\/5/).waitFor()
    expect({ busy: await disable.isDisabled(), probes: probes.length }).toEqual({ busy: true, probes: 2 })
  } finally {
    pending.resolve()
  }
  await check.waitFor()
  expect(probes).toEqual(models.map((id) => provider + '/' + id))
  await search.clear()
  for (const message of ['Model retired', '37 ms', 'Cooling down', 'Not tested — treat as unverified', 'Unverified — Dashboard offline']) {
    expect(await page.getByText(message, { exact: true }).isVisible()).toBe(true)
  }
  for (const [id, message] of [
    ['d-unverified', 'Not tested — treat as unverified'],
    ['e-offline', 'Unverified — Dashboard offline'],
  ]) {
    const row = page.getByRole('checkbox', { name: 'Select ' + id }).locator('..')
    expect(await row.getByText('Skipped', { exact: true }).isVisible()).toBe(true)
    expect(await row.getByText(message, { exact: true }).isVisible()).toBe(true)
  }
  const prompt = page.waitForEvent('dialog').then(async (dialog) => {
    await dialog.dismiss()
    return dialog.message()
  })
  await disable.click()
  expect(await prompt).toContain('a-dead')
  expect(changes).toEqual([{ provider, models: ['a-dead'], dryRun: true }])
  expect(await disabledIds()).toEqual([])
  page.once('dialog', (dialog) => dialog.accept())
  await disable.click()
  const enable = page.getByTitle(/^Enable this model/)
  await enable.waitFor()
  expect(changes.at(-1)).toEqual({ provider, models: ['a-dead'], dryRun: false })
  expect(await disabledIds()).toEqual(['a-dead'])
  expect(await disable.isDisabled()).toBe(true)
  const restored = page.waitForResponse((res) => res.url().endsWith('/api/models/disabled/' + provider))
  await enable.click()
  expect((await restored).ok()).toBe(true)
  expect(await disabledIds()).toEqual([])
  await page.reload()
  await check.waitFor()
  expect(await disable.isDisabled()).toBe(true)
}, 45_000)

test('a registered provider checks disabled entries too and a fresh pass replaces the failure', async () => {
  const { page, baseURL } = app
  const model = 'disabled-custom'
  const saved = await page.request.post(baseURL + '/api/models/custom', {
    data: { providerAlias: 'ds', models: [model, 'retry-me', 'check-again'] },
  })
  expect(saved.ok()).toBe(true)
  const disabled = await page.request.put(baseURL + '/api/models/disabled/ds', { data: [model] })
  expect(disabled.ok()).toBe(true)
  const probes: string[] = []
  await page.route('**/api/models/test', async (route) => {
    const { model } = route.request().postDataJSON()
    const first = !probes.includes(model)
    probes.push(model)
    if (first && model === 'ds/check-again') {
      return route.fulfill({ json: { ok: false, skipped: true, note: 'Account busy' } })
    }
    const failed = model === 'ds/disabled-custom' || (first && model === 'ds/retry-me')
    await route.fulfill({ json: failed ? { ok: false, error: 'Refused' } : { ok: true } })
  })
  await page.goto(baseURL + '/dashboard/providers/deepseek')
  await page.getByText('ds/retry-me', { exact: true }).waitFor()
  const check = page.getByRole('button', { name: /Check All Models/ })
  const disable = page.getByRole('button', { name: /Disable dead models/i })
  await check.click()
  const retry = page.getByRole('button').and(page.getByTitle('Refused', { exact: true }))
  await retry.waitFor()
  await check.waitFor()
  expect(probes).toContain('ds/disabled-custom')
  expect(probes.length).toBe(new Set(probes).size)
  const skippedRow = page.locator('div.group').filter({ has: page.getByText('ds/check-again', { exact: true }) })
  expect(await skippedRow.getByText('Skipped', { exact: true }).isVisible()).toBe(true)
  expect(await disable.isEnabled()).toBe(true)
  await retry.click()
  const retryRow = page.locator('div.group').filter({ has: page.getByText('ds/retry-me', { exact: true }) })
  await retryRow.getByTitle('Test Passed', { exact: true }).waitFor()
  expect(await disable.isDisabled()).toBe(true)
  expect(probes.filter((id) => id === 'ds/retry-me')).toHaveLength(2)
  await check.click()
  await skippedRow.getByTitle('Test Passed', { exact: true }).waitFor()
  await check.waitFor()
  expect(probes.filter((id) => id === 'ds/check-again')).toHaveLength(2)
  expect(await skippedRow.getByText('Skipped', { exact: true }).count()).toBe(0)
  expect(await disable.isDisabled()).toBe(true)
}, 30_000)
