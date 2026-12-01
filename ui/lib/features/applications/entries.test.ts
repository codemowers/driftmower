import assert from "node:assert/strict"
import { test } from "node:test"
import { inferredApplications, registeredApplications, otherHosts } from "./entries.ts"
import type { ApplicationEntry } from "./types.ts"

const app = (url: string, name = "agent"): ApplicationEntry => ({key: name + url, name, url, namespace: "apps", groups: [], description: null})

test("duplicate OIDC registrations with the same launch URL produce one tile", () => {
  assert.equal(registeredApplications([app("https://dashboard.example.com"), app("https://dashboard.example.com/", "old-client")]).length, 1)
  assert.equal(registeredApplications([app("https://dashboard.example.com/"), app("https://dashboard.example.com/ui")]).length, 2)
})

test("other hosts exclude registered hosts and collapse internal route paths", () => {
  const entries = [app("https://dashboard.example.com/api"), app("https://other.example.com/api"), app("https://other.example.com/"), app("https://solver.example.com/", "cm-acme-http-solver-abc")]
  assert.deepEqual(otherHosts(entries, [app("https://dashboard.example.com/")]).map(e => e.url), ["https://other.example.com/"])
})

test("Ingress inference prefers advertised root and UI paths over internal routes", () => {
  const entries = [app("https://editor.example.com/api"), app("https://editor.example.com/ui"), app("https://editor.example.com/"), app("https://console.example.com/long-public-path"), app("https://console.example.com/console")]
  assert.deepEqual(inferredApplications(entries, []).map(e => e.url), ["https://editor.example.com/", "https://console.example.com/console"])
  assert.ok(inferredApplications(entries, []).every(e => e.source === "ingress" && e.groups.length === 0))
})

test("Ingress inference avoids API-only, OAuth, health, solver and nonliteral routes", () => {
  const paths = ["/api", "/api-v1", "/v2", "/graphql", "/oauth2/callback", "/auth", "/login", "/signin-oidc", "/healthz", "/metrics", "/.well-known/openid-configuration", "/webhook", "/mcp", "/assets/app.js", "/ui/api", "/ui(/|$)(.*)", "/ui/[a-z]+", "/ui/.*", "/ui/%28.*%29", "/ui?next=/api", "/ui#callback", "/%ZZ"]
  assert.deepEqual(inferredApplications(paths.map(path => app(`https://service.example.com${path}`)), []), [])
  assert.deepEqual(inferredApplications([app("https://solver.example.com/", "cm-acme-http-solver-abc"), app("https://*.example.com/"), app("javascript:alert(1)"), app("https://user:secret@private.example.com/"), app("invalid")], []), [])
})

test("Ingress inference prefers HTTPS and retains only one entry per namespace and host", () => {
  const entries = [app("http://editor.example.com/"), app("https://editor.example.com/ui"), app("https://editor.example.com/ui/", "duplicate"), { ...app("https://editor.example.com/", "other-namespace"), namespace: "other" }]
  const inferred = inferredApplications(entries, [])
  assert.equal(inferred.length, 2)
  assert.ok(inferred.every(e => e.url.startsWith("https:")))
  assert.equal(inferred.find(e => e.namespace === "apps")?.url, "https://editor.example.com/ui")
})

test("OIDC registrations suppress inferred routes for their namespace and host", () => {
  assert.deepEqual(inferredApplications([app("https://editor.example.com/"), app("https://editor.example.com/ui")], [app("https://editor.example.com/custom-launch", "registered")]), [])
  assert.equal(inferredApplications([app("https://editor.example.com/")], [{ ...app("https://editor.example.com/"), namespace: "other" }]).length, 1)
  assert.deepEqual(registeredApplications([app("javascript:alert(1)"), app("invalid")]), [])
})
