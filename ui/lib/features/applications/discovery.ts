import type { ApplicationEntry } from "./types.ts"
import { inferredApplications, otherHosts, registeredApplications } from "./entries.ts"

export type ApplicationSource = {
  data?: { entries: ApplicationEntry[]; warnings: string[] }
  loading: boolean
  error?: string
}
export type ApplicationList =
  | { status: "loading" }
  | { status: "error"; message: string }
  | { status: "ready"; entries: ApplicationEntry[] }
export type ApplicationsState = { launcher: ApplicationList; inventory: ApplicationList; warnings: string[] }

export function applicationDiscovery(oidc: ApplicationSource, ingress: ApplicationSource): ApplicationsState {
  const registered = registeredApplications(oidc.data?.entries ?? []).map(entry => ({ ...entry, source: "oidc" as const }))
  const inferred = inferredApplications(ingress.data?.entries ?? [], registered)
  const applications = [...registered, ...inferred]
  const warnings = [...new Set([
    ...(oidc.data?.warnings ?? []), ...(ingress.data?.warnings ?? []),
    ...(oidc.error ? [`OIDC application discovery unavailable: ${oidc.error}`] : []),
    ...(ingress.error ? [`Ingress application discovery unavailable: ${ingress.error}`] : []),
  ])]
  let launcher: ApplicationList
  if (applications.length > 0) launcher = { status: "ready", entries: applications }
  else if (oidc.loading || ingress.loading) launcher = { status: "loading" }
  else if (!oidc.data && !ingress.data) launcher = { status: "error", message: "Neither OIDC registrations nor Ingress routes could be loaded." }
  else launcher = { status: "ready", entries: [] }
  const inventory: ApplicationList = ingress.data
    ? { status: "ready", entries: otherHosts(ingress.data.entries, applications) }
    : ingress.loading ? { status: "loading" }
    : { status: "error", message: ingress.error ?? "Ingress routes are unavailable." }
  return { launcher, inventory, warnings }
}
