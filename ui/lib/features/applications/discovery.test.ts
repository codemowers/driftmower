import assert from "node:assert/strict"
import { test } from "node:test"
import { applicationDiscovery, type ApplicationSource } from "./discovery.ts"
import type { ApplicationEntry } from "./types.ts"

const app = (url: string, name = "editor"): ApplicationEntry => ({ key: name + url, name, url, namespace: "apps", groups: [], description: null })
const ready = (entries: ApplicationEntry[]): ApplicationSource => ({ loading: false, data: { entries, warnings: [] } })

test("missing, forbidden or still-loading OIDC discovery does not block Ingress launchers", () => {
  for (const oidc of [ready([]), { loading: false, error: "OIDCClient API unavailable" }, { loading: false, error: "Forbidden" }, { loading: true }]) {
    const result = applicationDiscovery(oidc, ready([app("https://editor.example.com/")]))
    assert.equal(result.launcher.status, "ready")
    if (result.launcher.status !== "ready") throw new Error("launcher unavailable")
    assert.equal(result.launcher.entries[0].source, "ingress")
    assert.equal(result.launcher.entries[0].url, "https://editor.example.com/")
    assert.equal(result.warnings.length, oidc.error ? 1 : 0)
  }
})

test("registered metadata wins while other Ingress entrypoints fill the main list", () => {
  const registered = { ...app("https://editor.example.com/launch", "Registered editor"), groups: ["editors"], description: "Registered description" }
  const result = applicationDiscovery(ready([registered]), ready([app("https://editor.example.com/"), app("https://console.example.com/ui"), app("https://api.example.com/api")]))
  if (result.launcher.status !== "ready" || result.inventory.status !== "ready") throw new Error("lists unavailable")
  assert.equal(result.launcher.entries.length, 2)
  assert.deepEqual(result.launcher.entries[0], { ...registered, source: "oidc" })
  assert.deepEqual(result.inventory.entries.map(e => e.url), ["https://api.example.com/api"])
})

test("Ingress failure leaves registered applications visible and both failures remain errors", () => {
  const result = applicationDiscovery(ready([app("https://editor.example.com/")]), { loading: false, error: "Ingress listing forbidden" })
  assert.equal(result.launcher.status, "ready")
  assert.equal(result.inventory.status, "error")
  assert.match(result.warnings[0], /Ingress listing forbidden/)
  assert.equal(applicationDiscovery({ loading: false, error: "OIDC error" }, { loading: false, error: "Ingress error" }).launcher.status, "error")
  assert.equal(applicationDiscovery({ loading: false, error: "OIDC error" }, { loading: true }).launcher.status, "loading")
  assert.equal(applicationDiscovery(ready([]), ready([])).launcher.status, "ready")
})
