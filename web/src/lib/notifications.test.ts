// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { expect, test } from 'bun:test'
import { get } from 'svelte/store'
import { notifications } from './notifications'

test('a provider error reaches the toast as the server message', () => {
  const message = { error: { message: 'Connection unavailable', code: 'unavailable' } }
  const id = notifications.addNotification({ type: 'error', message, duration: 0 })
  try {
    expect(get(notifications).find(n => n.id === id)?.message).toBe('Connection unavailable')
  } finally {
    notifications.removeNotification(id)
  }
})
