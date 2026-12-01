import type { ApplicationEntry } from "./types.ts"

function endpoint(entry: ApplicationEntry): URL | undefined {
  let url: URL
  try {
    url = new URL(entry.url)
  } catch (error) {
    if (error instanceof TypeError) return undefined
    throw error
  }
  if (!["http:", "https:"].includes(url.protocol) || !url.hostname || url.hostname.includes("*") || url.username || url.password) return undefined
  return url
}

export function registeredApplications(entries: ApplicationEntry[]): ApplicationEntry[] {
  const seen = new Set<string>()
  return entries.filter(entry => {
    const url = endpoint(entry)?.href
    if (!url) return false
    const key = `${entry.namespace}/${url}`
    if (seen.has(key)) return false
    seen.add(key)
    return true
  })
}

const INTERNAL_ROUTE = /^(?:api(?:[-_].*)?|v\d+|graphql|grpc|metrics|healthz?|readyz?|livez?|readiness|liveness|oauth2?|oidc|auth|login|logout|signin(?:-oidc)?|signout(?:-callback-oidc)?|callbacks?|webhooks?|mcp|static|assets|\.well-known)$/i
const UI_ROUTE = /^(?:ui|app|apps|console|dashboard|web|admin)$/i

// These are advertised routes, not evidence that the browser can access the
// application. Never invent a host root when only an API route was observed.
export function inferredApplications(entries: ApplicationEntry[], registered: ApplicationEntry[]): ApplicationEntry[] {
  const claimed = new Set(registered.flatMap(entry => {
    const url = endpoint(entry)
    return url ? [`${entry.namespace}/${url.host}`] : []
  }))
  const candidates: { entry: ApplicationEntry; url: URL; rank: number }[] = []
  for (const entry of entries) {
    if (entry.name.startsWith("cm-acme-http-solver-")) continue
    const url = endpoint(entry)
    if (!url || url.search || url.hash) continue
    let path: string
    try { path = decodeURIComponent(url.pathname) } catch (error) {
      if (error instanceof URIError) continue
      throw error
    }
    if (/[()[\]*+?^$\\{}|\s]/.test(path)) continue
    const parts = path.split("/").filter(Boolean)
    if (parts.some(part => INTERNAL_ROUTE.test(part)) || /\.(?!html?$)[a-z0-9]+$/i.test(path)) continue
    candidates.push({ entry, url, rank: parts.length === 0 ? 0 : UI_ROUTE.test(parts[0]) ? 1 : 2 })
  }
  candidates.sort((a, b) => Number(b.url.protocol === "https:") - Number(a.url.protocol === "https:") || a.rank - b.rank || a.url.pathname.length - b.url.pathname.length || a.entry.key.localeCompare(b.entry.key))
  return candidates.flatMap(({ entry, url }) => {
    const key = `${entry.namespace}/${url.host}`
    if (claimed.has(key)) return []
    claimed.add(key)
    return [{ ...entry, url: url.href, source: "ingress" as const, groups: [] }]
  })
}

export function otherHosts(entries: ApplicationEntry[], registered: ApplicationEntry[]): ApplicationEntry[] {
  const valid = entries.filter(entry => endpoint(entry))
  const seen = new Set(registered.flatMap(entry => { const url = endpoint(entry); return url ? [`${entry.namespace}/${url.host}`] : [] }))
  return [...valid].sort((a, b) => new URL(a.url).pathname.length - new URL(b.url).pathname.length).filter(entry => {
    if (entry.name.startsWith("cm-acme-http-solver-")) return false
    const key = `${entry.namespace}/${new URL(entry.url).host}`
    if (seen.has(key)) return false
    seen.add(key)
    return true
  })
}
