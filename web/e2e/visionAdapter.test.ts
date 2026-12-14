// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { expect, test } from 'bun:test'
import { startDashboard } from './harness'

test('Vision Adapter expands each pool independently and saves edits beyond the preview', async () => {
  const app = await startDashboard(20475)
  const { page, baseURL } = app
  try {
    const vision = ['test/one', 'test/two', 'test/three', 'test/four', 'test/five']
    const audio = ['test/a', 'test/b', 'test/c', 'test/d']
    const settings = `${baseURL}/api/settings`
    const seed = await page.request.patch(settings, {
      data: {
        capacityAdapter: {
          vision: { enabled: true, roundRobin: true, models: vision },
          audioInput: { enabled: true, roundRobin: false, models: audio },
        },
      },
    })
    expect(seed.ok()).toBe(true)
    await page.goto(`${baseURL}/dashboard/combos`)
    await page.getByText(vision[0], { exact: true }).waitFor()
    const more = page.getByRole('button', { name: '+2 more', exact: true })
    expect(await more.isVisible()).toBe(true)
    expect(await page.getByText(vision[3], { exact: true }).isVisible()).toBe(false)
    await more.press('Enter')
    const list = page.getByRole('list', { name: 'Vision' })
    const rows = list.getByRole('listitem')
    await rows.last().getByText(vision[4], { exact: true }).waitFor()
    expect(await rows.locator('code').allTextContents()).toEqual(vision)
    expect(await rows.first().getByTitle('Move up').isDisabled()).toBe(true)
    expect(await rows.last().getByTitle('Move down').isDisabled()).toBe(true)
    expect(await page.getByRole('button', { name: '+1 more', exact: true }).isVisible()).toBe(true)
    expect(await page.getByText(audio[3], { exact: true }).isVisible()).toBe(false)
    const less = page.getByRole('button', { name: 'Show less', exact: true })
    expect(await less.getAttribute('aria-expanded')).toBe('true')
    await less.click()
    expect(await rows.count()).toBe(3)
    expect(await more.getAttribute('aria-expanded')).toBe('false')
    await more.click()

    async function edit(index: number, action: string) {
      const saved = page.waitForResponse(res => res.url() === settings && res.request().method() === 'PATCH')
      await rows.nth(index).getByTitle(action).click()
      expect((await saved).ok()).toBe(true)
    }
    await edit(3, 'Move up')
    expect(await rows.locator('code').allTextContents()).toEqual([vision[0], vision[1], vision[3], vision[2], vision[4]])
    await less.click()
    await edit(2, 'Move down')
    expect(await rows.locator('code').allTextContents()).toEqual(vision)
    await edit(4, 'Remove model')
    await edit(3, 'Remove model')
    expect(await rows.count()).toBe(3)
    expect(await less.isVisible()).toBe(false)
    const { capacityAdapter } = await (await page.request.get(settings)).json()
    expect(capacityAdapter.vision.models).toEqual(vision.slice(0, 3))
    expect(capacityAdapter.vision.roundRobin).toBe(true)
    expect(capacityAdapter.audioInput.models).toEqual(audio)
  } finally {
    await app.stop()
  }
}, 90_000)
