// 9RouterX — port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
// The modal has no testable module of its own: the acceptance is that a dropped
// file is size-checked before it is read whole, which is an ordering fact about
// the component source. Same "source is the contract" pattern as
// LoginView.test.ts.
import { describe, expect, it } from 'bun:test'
import { readFileSync } from 'node:fs'

const source = readFileSync(new URL('./ImportProviderModal.svelte', import.meta.url), 'utf8')

describe('ImportProviderModal file import', () => {
  it('rejects an oversized file before reading it', () => {
    const check = source.indexOf('SHARE_FILE_MAX_CHARS')
    const read = source.indexOf('file.text()')
    expect(read).toBeGreaterThan(-1)
    expect(check).toBeGreaterThan(-1)
    expect(check).toBeLessThan(read)
  })
})
