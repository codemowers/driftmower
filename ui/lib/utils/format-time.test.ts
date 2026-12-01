import assert from "node:assert/strict"
import test from "node:test"
import { relativeTimeFromNow } from "./format-time.ts"

test("relative times show the largest unit and the next lower one", () => {
  const now = Date.parse("2026-12-01T12:00:00Z")
  const ago = (ms: number) => new Date(now - ms).toISOString()
  const day = 24 * 60 * 60 * 1000
  assert.equal(relativeTimeFromNow(ago(40 * day), now), "1 month 10 days ago")
  assert.equal(relativeTimeFromNow(ago(30 * day), now), "1 month ago")
  assert.equal(relativeTimeFromNow(ago(400 * day), now), "1 year 1 month ago")
  assert.equal(relativeTimeFromNow(ago(3 * day + 4 * 3600_000), now), "3 days 4 hours ago")
  assert.equal(relativeTimeFromNow(ago(15 * day + 7 * 3600_000), now), "15 days ago")
  assert.equal(relativeTimeFromNow(ago(9 * 30 * day + 20 * day), now), "9 months 20 days ago")
  assert.equal(relativeTimeFromNow(ago(2 * 3600_000 + 5 * 60_000), now), "2 hours 5 minutes ago")
  assert.equal(relativeTimeFromNow(ago(60_000), now), "1 minute ago")
  assert.equal(relativeTimeFromNow(ago(10_000), now), "just now")
  assert.equal(relativeTimeFromNow(new Date(now + 2 * day + 3600_000).toISOString(), now), "in 2 days 1 hour")
  assert.equal(relativeTimeFromNow("not a date", now), "not a date")
})
