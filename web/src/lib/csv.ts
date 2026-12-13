// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
// CSV cells come from peer-influenced text (model ids, provider names), so
// quoting alone is not enough: a spreadsheet evaluates a cell that starts with
// =, +, -, @, tab or CR as a formula. Prefix those with a quote to keep them
// text, then apply RFC 4180 quoting.
export function csvCell(value: unknown): string {
  let s = value == null ? '' : String(value)
  if (/^[=+\-@\t\r]/.test(s)) s = `'${s}`
  return `"${s.replaceAll('"', '""')}"`
}

export function csvRow(cells: unknown[]): string {
  return cells.map(csvCell).join(',')
}
