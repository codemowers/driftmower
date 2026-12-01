const MINUTE_MS = 60 * 1000
const HOUR_MS = 60 * MINUTE_MS
const DAY_MS = 24 * HOUR_MS

// Largest unit first; each age shows its unit and the next lower one.
const AGE_UNITS: Array<[string, number]> = [
  ["year", 365 * DAY_MS],
  ["month", 30 * DAY_MS],
  ["day", DAY_MS],
  ["hour", HOUR_MS],
  ["minute", MINUTE_MS],
]

const count = (n: number, unit: string) => `${n} ${unit}${n === 1 ? "" : "s"}`

// "1 month 10 days ago", "3 hours 5 minutes ago", "in 2 days 4 hours": the
// largest whole unit, plus the remainder in the next lower unit while the
// largest count is small enough for it to matter ("15 days ago", not hours).
export function relativeTimeFromNow(iso: string, now = Date.now()): string {
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return iso
  const diffMs = t - now
  const absMs = Math.abs(diffMs)
  const index = AGE_UNITS.findIndex(([, ms]) => absMs >= ms)
  if (index < 0) return diffMs > 0 ? "in less than a minute" : "just now"
  const [unit, ms] = AGE_UNITS[index]
  const whole = Math.floor(absMs / ms)
  let text = count(whole, unit)
  const lower = AGE_UNITS[index + 1]
  if (lower && whole < 10) {
    const rest = Math.floor((absMs - whole * ms) / lower[1])
    if (rest > 0) text += ` ${count(rest, lower[0])}`
  }
  return diffMs > 0 ? `in ${text}` : `${text} ago`
}

const UNITS: Array<[string, number]> = [
  ["year", 365 * DAY_MS],
  ["month", 30 * DAY_MS],
  ["week", 7 * DAY_MS],
  ["day", DAY_MS],
  ["hour", HOUR_MS],
  ["minute", MINUTE_MS],
]

// Bare duration since a past timestamp: "4 weeks", "3 months".
export function durationFromNow(iso: string): string {
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return iso
  const absMs = Math.abs(Date.now() - t)
  for (const [unit, ms] of UNITS) {
    if (absMs >= ms) {
      const n = Math.round(absMs / ms)
      return `${n} ${unit}${n === 1 ? "" : "s"}`
    }
  }
  return "less than a minute"
}

const COMPACT_UNITS: Array<[string, number]> = [
  ["y",  365 * 24 * 60 * 60 * 1000],
  ["mo",  30 * 24 * 60 * 60 * 1000],
  ["w",    7 * 24 * 60 * 60 * 1000],
  ["d",        24 * 60 * 60 * 1000],
  ["h",             60 * 60 * 1000],
  ["m",                  60 * 1000],
]

// Compact variant of relativeTimeFromNow: "6h ago", "3mo ago", "in 5mo".
export function compactRelativeTimeFromNow(iso: string): string {
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return iso
  const diffMs = t - Date.now()
  const absMs = Math.abs(diffMs)
  const future = diffMs > 0
  for (const [short, ms] of COMPACT_UNITS) {
    if (absMs >= ms) {
      const n = Math.round(absMs / ms)
      return future ? `in ${n}${short}` : `${n}${short} ago`
    }
  }
  return future ? "soon" : "just now"
}

// "Jul 2" — month + day, for compact deploy-date captions.
export function shortDate(iso: string): string {
  const date = new Date(iso)
  return Number.isNaN(date.getTime())
    ? "—"
    : date.toLocaleDateString("en", { month: "short", day: "numeric" })
}

// kubectl-style age: day-centric
export function kubectlAge(iso: string): string {
  const ms = Date.now() - Date.parse(iso)
  if (Number.isNaN(ms)) return "—"
  const s = Math.floor(ms / 1000)
  const m = Math.floor(s / 60)
  const h = Math.floor(m / 60)
  const d = Math.floor(h / 24)
  if (s < 60) return `${s}s`
  if (m < 60) return `${m}m`
  if (h < 48) return `${h}h`
  if (d < 365 * 2) return `${d}d`
  return `${Math.floor(d / 365)}y`
}

export function isoDate(iso: string): string {
  return iso.slice(0, 10)
}
