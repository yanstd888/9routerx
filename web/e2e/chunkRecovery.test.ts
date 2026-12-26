// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
/**
 * A tab left open across a deploy holds the previous entry bundle, so the chunk
 * it asks for on the next tab switch is a hashed file the new binary does not
 * embed. Before `loadView`, that import rejected into an `{#await}` block with
 * no `{:catch}`: the spinner never resolved and the sidebar looked dead while
 * the already-loaded view kept working.
 *
 * The blocked chunk here stands in for that deploy. The tab must reload itself
 * once and, when the retry fails the same way, show a reload panel instead of
 * spinning forever.
 */
import { afterAll, beforeAll, expect, test } from 'bun:test'
import { chromium, type Browser } from 'playwright'

import { PASSWORD, startDashboard, type Dashboard } from './harness'

let app: Dashboard
let browser: Browser

beforeAll(async () => {
  app = await startDashboard(20489)
  // This context owns its own service-worker policy: the app's SW answers
  // module requests from its fetch handler, and a Playwright route does not
  // intercept requests a service worker makes. Blocking it is what makes the
  // chunk failure reach the page.
  browser = await chromium.launch()
}, 90_000)

afterAll(async () => {
  await browser?.close()
  await app?.stop()
})

test('an unreachable lazily loaded view shows a reload panel, not an endless spinner', async () => {
  const context = await browser.newContext({ serviceWorkers: 'block', viewport: { width: 1440, height: 900 } })
  const page = await context.newPage()
  try {
    await page.goto(app.baseURL + '/login')
    await page.locator('#login-password').fill(PASSWORD)
    await page.getByRole('button', { name: 'sign in', exact: true }).click()
    await page.waitForURL('**/dashboard/**')

    // The deploy replaced this chunk's hashed name; every request for it fails.
    const blocked = '**/assets/CombosView-*.js'
    await page.route(blocked, (route) => route.abort())

    await page.getByText('Combo & Vision Adapter', { exact: true }).first().click()

    // The first failure spends this tab's one automatic reload. The reloaded
    // tab asks for the same missing chunk, so the panel is what is shown.
    const panel = page.getByRole('alert').filter({ hasText: 'This page could not be loaded' })
    await panel.waitFor({ timeout: 30_000 })
    expect(await panel.innerText()).toContain('This page could not be loaded')
    expect(new URL(page.url()).pathname).toBe('/dashboard/combos')

    // With the chunk reachable again, the panel's button recovers the view.
    await page.unroute(blocked)
    await page.getByRole('button', { name: 'Reload' }).click()
    await page.getByText('Model Combos', { exact: false }).first().waitFor({ timeout: 20_000 })
  } finally {
    await context.close()
  }
}, 90_000)