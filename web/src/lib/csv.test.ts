// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { describe, expect, test } from 'bun:test'
import { csvCell, csvRow } from './csv'

describe('csvCell', () => {
  test('neutralizes spreadsheet formulas', () => {
    for (const lead of ['=', '+', '-', '@', '\t', '\r']) {
      const cell = csvCell(`${lead}cmd|'/C calc'!A0`)
      expect(cell.startsWith(`"'`)).toBe(true)
    }
  })

  test('quotes cells and doubles embedded quotes', () => {
    expect(csvCell('say "hi"')).toBe('"say ""hi"""')
  })

  test('quotes commas and newlines so they stay inside one cell', () => {
    expect(csvCell('a,b')).toBe('"a,b"')
    expect(csvCell('a\nb')).toBe('"a\nb"')
  })

  test('keeps plain values readable', () => {
    expect(csvCell('gpt-4o')).toBe('"gpt-4o"')
    expect(csvCell(12)).toBe('"12"')
    expect(csvCell(null)).toBe('""')
  })
})

describe('csvRow', () => {
  test('joins escaped cells with commas', () => {
    expect(csvRow(['Model', '=evil()', 3])).toBe('"Model","\'=evil()","3"')
  })
})
