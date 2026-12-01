import assert from "node:assert/strict"
import { test } from "node:test"
import {
  authorizationResources,
  noTokenResponse,
  notConfiguredResponse,
  platformManagerRequestUrl,
  platformManagerTarget,
  readTokenResponse,
  serialQueue,
  TokenGrantError,
  tokenUsable,
  unreachableResponse,
} from "./platform-manager.ts"

const mcpUrl = "https://mcp.driftmower.example.test/mcp"
const browserClient = { clientId: "driftmower.driftmower-ui", nativeClientId: "driftmower.mcp" }

test("platform-manager is a hosted-dashboard feature for its own cluster and browser client", () => {
  const deployment = { mcpUrl, platformManagerUrl: "https://platform-manager.example.test/" }
  assert.deepEqual(platformManagerTarget(deployment, mcpUrl, browserClient), {
    url: "https://platform-manager.example.test",
    resource: "https://platform-manager.example.test/api",
  })
  assert.equal(
    platformManagerTarget({ ...deployment, platformManagerResource: "https://pm-api.example.test" }, mcpUrl, browserClient)?.resource,
    "https://pm-api.example.test",
  )
  assert.equal(platformManagerTarget({ mcpUrl }, mcpUrl, browserClient), null)
  assert.equal(platformManagerTarget({ ...deployment, platformManagerUrl: " " }, mcpUrl, browserClient), null)
  // Desktop discovery has no fixed MCP URL, and another cluster is not this platform-manager's.
  assert.equal(platformManagerTarget({ platformManagerUrl: deployment.platformManagerUrl }, mcpUrl, browserClient), null)
  assert.equal(platformManagerTarget(deployment, "https://mcp.other.example.test/mcp", browserClient), null)
  // A loopback dashboard signs in with the native client, which may not request it.
  assert.equal(platformManagerTarget(deployment, mcpUrl, { clientId: "driftmower.mcp", nativeClientId: "driftmower.mcp" }), null)
})

test("authorization names platform-manager's resource beside the MCP resource only when configured", () => {
  const target = { url: "https://pm.example.test", resource: "https://pm.example.test/api" }
  assert.equal(authorizationResources(mcpUrl, null), mcpUrl)
  assert.deepEqual(authorizationResources(mcpUrl, target), [mcpUrl, target.resource])
  assert.equal(authorizationResources(mcpUrl, { ...target, resource: mcpUrl }), mcpUrl)
})

test("request URLs join the base URL and API path", () => {
  const target = { url: "https://pm.example.test", resource: "https://pm.example.test/api" }
  assert.equal(platformManagerRequestUrl(target, "/api/sandboxes"), "https://pm.example.test/api/sandboxes")
  assert.equal(platformManagerRequestUrl(target, "api/sandboxes/a1b2c3-demo/kubeconfig"), "https://pm.example.test/api/sandboxes/a1b2c3-demo/kubeconfig")
})

test("token responses keep the rotated refresh token and expiry, and OAuth errors fail the grant", () => {
  assert.deepEqual(readTokenResponse(200, { access_token: "at", refresh_token: "rt2", expires_in: 600 }, 1000), {
    accessToken: "at",
    refreshToken: "rt2",
    expiresAt: 1600,
  })
  assert.deepEqual(readTokenResponse(200, { access_token: "at" }, 0), { accessToken: "at", refreshToken: undefined, expiresAt: 3600 })
  assert.throws(
    () => readTokenResponse(400, { error: "invalid_target", error_description: "resource not allowed" }, 0),
    (error: unknown) => error instanceof TokenGrantError && error.message === "invalid_target: resource not allowed",
  )
  assert.throws(() => readTokenResponse(200, {}, 0), TokenGrantError)
  assert.throws(() => readTokenResponse(502, null, 0), /HTTP 502/)
})

test("cached tokens are reused until a minute before expiry", () => {
  const token = { accessToken: "at", expiresAt: 1000 }
  assert.equal(tokenUsable(token, 900), true)
  assert.equal(tokenUsable(token, 940), false)
  assert.equal(tokenUsable(undefined, 0), false)
})

test("refresh grants run one at a time, and a failure does not block the next", async () => {
  const serial = serialQueue()
  const order: string[] = []
  let release!: () => void
  const first = serial(() => new Promise<void>(resolve => { release = () => { order.push("first"); resolve() } }))
  const failing = serial(async () => { order.push("failing"); throw new Error("grant failed") })
  const last = serial(async () => { order.push("last"); return 3 })
  await Promise.resolve()
  assert.deepEqual(order, [])
  release()
  await first
  await assert.rejects(failing, /grant failed/)
  assert.equal(await last, 3)
  assert.deepEqual(order, ["first", "failing", "last"])
})

test("failures map to the statuses the Sandboxes views explain", async () => {
  assert.equal(notConfiguredResponse().status, 404)
  const noToken = noTokenResponse("invalid_target")
  assert.equal(noToken.status, 401)
  assert.deepEqual(await noToken.json(), { error: "not authenticated", detail: "invalid_target" })
  const unreachable = unreachableResponse("Failed to fetch")
  assert.equal(unreachable.status, 503)
  assert.deepEqual(await unreachable.json(), { error: "platform-manager unreachable", cause: "Failed to fetch" })
})
