import { describe, expect, test } from 'bun:test'
import ru from '../locales/ru.json'
import zh from '../locales/zh.json'
import id from '../locales/id.json'
import { formatCountLabel } from './i18n-count'

const one = '{count} connection'
const other = '{count} connections'

describe('localized count labels', () => {
  test.each([
    [0, '0 подключений'],
    [1, '1 подключение'],
    [2, '2 подключения'],
    [5, '5 подключений'],
    [11, '11 подключений'],
    [21, '21 подключение'],
    [22, '22 подключения'],
    [25, '25 подключений'],
  ] as const)('uses Russian plural rules for %i', (count, expected) => {
    expect(formatCountLabel('ru', ru, count, one, other)).toBe(expected)
  })

  test('preserves English singular and plural fallbacks', () => {
    expect(formatCountLabel('en', {}, 1, one, other)).toBe('1 connection')
    expect(formatCountLabel('en', {}, 2, one, other)).toBe('2 connections')
  })

  test('does not append English suffixes to Chinese or Indonesian words', () => {
    for (const count of [1, 2, 21]) {
      expect(formatCountLabel('zh', zh, count, one, other)).toBe(`${count} 连接`)
      expect(formatCountLabel('id', id, count, one, other)).toBe(`${count} koneksi`)
    }
  })

  test('supports a full phrase with additional placeholders', () => {
    const phrase = '{count} results for “{query}”'
    expect(formatCountLabel('ru', ru, 2, '{count} result for “{query}”', phrase))
      .toBe('2 результата для «{query}»')
  })

  test.each([
    ['{count} members', '1 участник', '2 участника', '5 участников'],
    ['{count} mode(s)', '1 режим', '2 режима', '5 режимов'],
    ['{count} voices', '1 голос', '2 голоса', '5 голосов'],
    ['{count} provider(s) of {total}', '1 провайдер из {total}', '2 провайдера из {total}', '5 провайдеров из {total}'],
    ['Last {count} days', 'За 1 день', 'За 2 дня', 'За 5 дней'],
    ['Last {count} hours', 'За 1 час', 'За 2 часа', 'За 5 часов'],
    ['Showing the most recent {count} entries — raise the limit to page further',
      'Показано: 1 запись — увеличьте лимит для просмотра следующих страниц',
      'Показано: 2 записи — увеличьте лимит для просмотра следующих страниц',
      'Показано: 5 записей — увеличьте лимит для просмотра следующих страниц'],
  ] as const)('uses the correct forms in %s', (template, one, few, many) => {
    expect(formatCountLabel('ru', ru, 1, template)).toBe(one)
    expect(formatCountLabel('ru', ru, 2, template)).toBe(few)
    expect(formatCountLabel('ru', ru, 5, template)).toBe(many)
  })

  test('uses the same fallback template if English has a fixed label', () => {
    expect(formatCountLabel('en', {}, 2, '{count} mode(s)')).toBe('2 mode(s)')
  })
})
