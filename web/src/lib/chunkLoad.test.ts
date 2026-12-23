// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
import assert from 'node:assert'
import { afterEach, describe, it } from 'node:test'

import {
  installChunkPreloadRecovery,
  isChunkLoadError,
  loadView,
  recoverFromChunkError,
} from './chunkLoad'

type Listener = (event: { type: string; preventDefault(): void; defaultPrevented: boolean }) => void

const STUBBED_GLOBALS = ['window', 'sessionStorage'] as const

// bun test shares one process, so the stubs are restored from their descriptors
// instead of being deleted outright: a global that was absent must go back to
// absent, and one the runner already provides must not be clobbered.
const pristine = STUBBED_GLOBALS.map(
  (key) => [key, Object.getOwnPropertyDescriptor(globalThis, key)] as const
)

afterEach(() => {
  for (const [key, descriptor] of pristine) {
    if (descriptor) {
      Object.defineProperty(globalThis, key, descriptor)
    } else {
      delete (globalThis as unknown as Record<string, unknown>)[key]
    }
  }
})

function stubBrowser() {
  const store = new Map<string, string>()
  const listeners: Record<string, Listener[]> = {}
  let reloads = 0
  const windowStub = {
    location: { reload: () => { reloads++ } },
    addEventListener: (type: string, fn: Listener) => {
      ;(listeners[type] ??= []).push(fn)
    },
  }
  const g = globalThis as unknown as Record<string, unknown>
  g.window = windowStub
  g.sessionStorage = {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => { store.set(key, value) },
    removeItem: (key: string) => { store.delete(key) },
  }
  return {
    store,
    reloads: () => reloads,
    fire: (type: string) => {
      const event = { type, defaultPrevented: false, preventDefault() { this.defaultPrevented = true } }
      for (const fn of listeners[type] ?? []) fn(event)
      return event
    },
  }
}

const chunkGap = () =>
  new TypeError('Failed to fetch dynamically imported module: http://127.0.0.1/assets/CombosView-old.js')

describe('isChunkLoadError', () => {
  it('recognises every browser message for a missing chunk', () => {
    for (const message of [
      'Failed to fetch dynamically imported module: /assets/x.js',
      'error loading dynamically imported module',
      'Importing a module script failed.',
      'Unable to preload CSS for /assets/x.css',
      'ChunkLoadError: Loading chunk 42 failed.',
      'Failed to load module script: Expected a JavaScript module script but the server responded with a MIME type of "text/plain".',
    ]) {
      assert.equal(isChunkLoadError(new Error(message)), true, message)
    }
  })

  it('does not treat an ordinary render error as a chunk gap', () => {
    assert.equal(isChunkLoadError(new Error('Cannot read properties of undefined')), false)
    assert.equal(isChunkLoadError('boom'), false)
    assert.equal(isChunkLoadError(undefined), false)
  })
})

describe('loadView', () => {
  it('resolves the module and leaves the retry flag alone', async () => {
    // Another lazy view mounting in the same page load must not reset the flag:
    // that is what turned the recovery into a reload loop.
    const browser = stubBrowser()
    browser.store.set('9routerx_chunk_recovery', '1')
    const mod = await loadView(async () => ({ default: 'view' }))
    assert.equal(mod.default, 'view')
    assert.equal(browser.store.get('9routerx_chunk_recovery'), '1')
  })

  it('reloads once on a stale chunk, then leaves the retry to the operator', async () => {
    const browser = stubBrowser()
    await assert.rejects(
      () => loadView(async () => { throw chunkGap() }),
      /dynamically imported module/
    )
    assert.equal(browser.reloads(), 1)
    assert.equal(browser.store.get('9routerx_chunk_recovery') !== undefined, true)

    await assert.rejects(() => loadView(async () => { throw chunkGap() }))
    assert.equal(browser.reloads(), 1, 'a broken deploy must not reload-loop the tab')
  })

  it('rethrows a non-chunk error without reloading', async () => {
    const browser = stubBrowser()
    await assert.rejects(() => loadView(async () => { throw new Error('render failed') }), /render failed/)
    assert.equal(browser.reloads(), 0)
  })

  it('does nothing for a non-chunk error', () => {
    const browser = stubBrowser()
    assert.equal(recoverFromChunkError(new Error('render failed')), false)
    assert.equal(browser.reloads(), 0)
  })
})

describe('installChunkPreloadRecovery', () => {
  it('reloads once for a vite:preloadError and stops the default error report', () => {
    const browser = stubBrowser()
    installChunkPreloadRecovery()

    const first = browser.fire('vite:preloadError')
    assert.equal(browser.reloads(), 1)
    assert.equal(first.defaultPrevented, true)

    const second = browser.fire('vite:preloadError')
    assert.equal(browser.reloads(), 1)
    assert.equal(second.defaultPrevented, false)
  })
})