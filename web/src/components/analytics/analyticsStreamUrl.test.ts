// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { describe, expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

const source = readFileSync(resolve(import.meta.dirname, 'AnalyticsView.svelte'), 'utf8')

describe('usage stream URL', () => {
  test('does not put the API key in the request URL', () => {
    // The key belongs in the Authorization header only; a query copy is
    // recorded by reverse proxies and log pipelines.
    expect(source).not.toContain('/api/usage/stream?key=')
  })
})
