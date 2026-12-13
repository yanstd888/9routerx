// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { describe, expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

const source = readFileSync(resolve(import.meta.dirname, 'ProviderDetailView.svelte'), 'utf8')

describe('Add Model surface', () => {
  test('the shared modal is rendered for compatible nodes too', () => {
    // The modal used to sit behind {#if !isCompatibleNode}, so a compatible
    // node (a custom provider) could only add an id - no Capabilities,
    // Thinking or Token limits. The wrapper must stay gone.
    const at = source.indexOf('<AddCustomModelModal')
    expect(at).toBeGreaterThan(-1)
    const before = source.slice(Math.max(0, at - 200), at)
    expect(before).not.toContain('{#if !isCompatibleNode}')
  })

  test('the compatible branch opens it instead of its own inline field', () => {
    expect(source).toContain('onclick={() => (showAddCustomModelModal = true)}')
    expect(source).not.toContain('new-compatible-model-input')
  })

  test('the compatible bulk actions keep the provider wording', () => {
    expect(source).toContain('Check All Models (${compatibleRows.length})')
    expect(source).toContain("t('Disable dead models')")
  })
})
