// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
// Port of upstream src/store/notificationStore.js (zustand) to a Svelte store.
// Global toast notification system used across dashboard pages.
import { writable } from 'svelte/store'
import { formatApiError } from '../api/client'

export type NotificationType = 'success' | 'error' | 'warning' | 'info'

export interface Notification {
  id: number
  type: NotificationType
  message: string
  title?: string | null
  duration: number
  dismissible: boolean
}

let idCounter = 0

function createNotificationStore() {
  const { subscribe, update } = writable<Notification[]>([])

  function removeNotification(id: number) {
    update((list) => list.filter((n) => n.id !== id))
  }

  function addNotification(opts: {
    type?: NotificationType
    message: unknown
    title?: string | null
    duration?: number
    dismissible?: boolean
  }): number {
    const id = ++idCounter
    const entry: Notification = {
      id,
      type: opts.type || 'info',
      message: typeof opts.message === 'string' ? opts.message : formatApiError(opts.message),
      title: opts.title || null,
      duration: opts.duration ?? 5000,
      dismissible: opts.dismissible ?? true,
    }
    update((list) => [...list, entry])
    if (entry.duration > 0) {
      setTimeout(() => removeNotification(id), entry.duration)
    }
    return id
  }

  return {
    subscribe,
    addNotification,
    removeNotification,
    clearAll: () => update(() => []),
    success: (message: string, title?: string | null) =>
      addNotification({ type: 'success', message, title }),
    error: (message: unknown, title?: string | null) =>
      addNotification({ type: 'error', message, title, duration: 8000 }),
    warning: (message: string, title?: string | null) =>
      addNotification({ type: 'warning', message, title }),
    info: (message: string, title?: string | null) =>
      addNotification({ type: 'info', message, title }),
  }
}

export const notifications = createNotificationStore()
