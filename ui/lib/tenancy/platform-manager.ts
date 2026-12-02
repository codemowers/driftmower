// The browser calls platform-manager directly with an access token for
// platform-manager's own RFC 8707 resource, minted from the dashboard's
// Passmower grant. Failures are reported as the HTTP statuses the Sandboxes
// views already understand: 404 not configured, 401 no token, 503 unreachable.

export type PlatformManagerTarget = { url: string; resource: string }

type DeploymentSettings = { mcpUrl?: string; platformManagerUrl?: string; platformManagerResource?: string }
type ClientSettings = { clientId: string; nativeClientId?: string }

// Only the hosted dashboard's own cluster, signed in through its browser
// client, may ask for platform-manager's resource: that client is the one
// allowed to request it, and the loopback (desktop/development) client is not.
export function platformManagerTarget(
  deployment: DeploymentSettings,
  endpoint: string,
  client: ClientSettings,
): PlatformManagerTarget | null {
  const url = deployment.platformManagerUrl?.trim().replace(/\/+$/, "")
  if (!url || !deployment.mcpUrl || endpoint !== deployment.mcpUrl) return null
  if (client.nativeClientId && client.clientId === client.nativeClientId) return null
  return { url, resource: deployment.platformManagerResource?.trim() || `${url}/api` }
}

// Passmower mints refresh-grant tokens only for resources named in the
// original authorization request, so platform-manager's resource joins the
// MCP resource there. Token requests always name exactly one of them.
export function authorizationResources(mcpResource: string, target: PlatformManagerTarget | null): string | string[] {
  return target && target.resource !== mcpResource ? [mcpResource, target.resource] : mcpResource
}

export function platformManagerRequestUrl(target: PlatformManagerTarget, path: string): string {
  return `${target.url}/${path.replace(/^\/+/, "")}`
}

export type ResourceToken = { accessToken: string; refreshToken?: string; expiresAt: number }

const EXPIRY_SKEW_SECONDS = 60

export class TokenGrantError extends Error {}

// Reads a token endpoint response; an OAuth error or a body without an access
// token is a failed grant.
export function readTokenResponse(status: number, body: unknown, nowSeconds: number): ResourceToken {
  const record = (body && typeof body === "object" ? body : {}) as Record<string, unknown>
  if (status < 200 || status >= 300 || typeof record.access_token !== "string" || !record.access_token) {
    const error = typeof record.error === "string" ? record.error : `HTTP ${status}`
    const description = typeof record.error_description === "string" ? `: ${record.error_description}` : ""
    throw new TokenGrantError(`${error}${description}`)
  }
  const expiresIn = typeof record.expires_in === "number" ? record.expires_in : 3600
  return {
    accessToken: record.access_token,
    refreshToken: typeof record.refresh_token === "string" && record.refresh_token ? record.refresh_token : undefined,
    expiresAt: nowSeconds + expiresIn,
  }
}

export function tokenUsable(token: ResourceToken | undefined, nowSeconds: number): token is ResourceToken {
  return !!token && nowSeconds < token.expiresAt - EXPIRY_SKEW_SECONDS
}

// Passmower rotates a public client's refresh token on every use and revokes
// the grant when a consumed one is presented again, so every refresh grant on
// a session (renewals and resource tokens alike) must run one at a time.
export function serialQueue(): <T>(task: () => Promise<T>) => Promise<T> {
  let tail: Promise<unknown> = Promise.resolve()
  return task => {
    const run = tail.then(task, task)
    tail = run.catch(() => undefined)
    return run
  }
}

export function notConfiguredResponse(): Response {
  return Response.json({ error: "platform-manager is not configured" }, { status: 404 })
}

export function noTokenResponse(detail: string): Response {
  return Response.json({ error: "not authenticated", detail }, { status: 401 })
}

export function unreachableResponse(cause: string): Response {
  return Response.json({ error: "platform-manager unreachable", cause }, { status: 503 })
}
