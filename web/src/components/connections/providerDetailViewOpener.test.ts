// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { describe, expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

const source = readFileSync(resolve(import.meta.dirname, 'ProviderDetailView.svelte'), 'utf8')

describe('OAuth popups', () => {
  test('open without an opener reference', () => {
    const calls = source.match(/window\.open\([^)]*\)/g) ?? []
    expect(calls.length).toBeGreaterThan(0)
    // Without noopener the popup can navigate the authenticated dashboard tab.
    for (const call of calls) {
      expect(call).toContain('noopener')
    }
  })
})
