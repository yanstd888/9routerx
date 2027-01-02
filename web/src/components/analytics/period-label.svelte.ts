// 9RouterX — source port and modifications by the maintainers — https://github.com/yanstd888/9routerx
import { t, tCount } from '../../lib/i18n.svelte'
import { PERIODS, periodLabel, type Period } from './types'

/** Present preset and custom analytics windows in the current locale. */
export function localizedPeriodLabel(period: Period): string {
  const label = periodLabel(period)
  if (PERIODS.some((preset) => preset.value === period)) return t(label)
  const custom = /^Last (\d+) (days|hours)$/.exec(label)
  if (!custom) return t(label)
  const template = custom[2] === 'days' ? 'Last {count} days' : 'Last {count} hours'
  return tCount(Number(custom[1]), template)
}
