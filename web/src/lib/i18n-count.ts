// 9RouterX — source port and modifications by the maintainers — https://github.com/yanstd888/9routerx

/** Count templates use the plural source phrase followed by a CLDR category,
 * e.g. "{count} connections.few". Other locales can use the source phrase
 * itself. The English singular and plural phrases remain the fallbacks.
 */
export function formatCountLabel(
  locale: string,
  dictionary: Readonly<Record<string, string>>,
  count: number,
  one: string,
  other = one,
): string {
  const category = new Intl.PluralRules(locale).select(count)
  const fallback = count === 1 ? one : other
  const template = dictionary[`${other}.${category}`] ?? dictionary[fallback] ?? dictionary[other] ?? fallback
  return template.replaceAll('{count}', String(count))
}
