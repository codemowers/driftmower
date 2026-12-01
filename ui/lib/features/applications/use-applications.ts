"use client"

import { callTool } from "@/browser/connection"
import { useCallback } from "react"
import { useQuery } from "@/lib/hooks/use-query"
import { useKubeconfigState } from "@/lib/kubernetes/context-state"
import { applicationDiscovery, type ApplicationsState } from "./discovery"
import type { ApplicationEntry } from "./types"

export type { ApplicationsState } from "./discovery"

// Both lists can be narrowed by the current namespace selection.
export function scopedHosts(entries: ApplicationEntry[], namespaces: string[] | null): ApplicationEntry[] {
  if (!namespaces) return entries
  const scope = new Set(namespaces)
  return entries.filter(e => e.namespace !== null && scope.has(e.namespace))
}

export function useApplications(): ApplicationsState {
  const endpoint = useKubeconfigState(s => s.endpoint)
  const identity = useKubeconfigState(s => s.selectedKey)
  const key = JSON.stringify([endpoint, identity, "applications"])
  const loadOIDC = useCallback(async (signal: AbortSignal) => {
    const result = await callTool<{ oidcClients: ApplicationEntry[]; warnings: string[] }>("list_oidc_clients", {}, signal)
    return { entries: result.oidcClients, warnings: result.warnings }
  }, [])
  const loadIngress = useCallback(async (signal: AbortSignal) => {
    const result = await callTool<{ applications: ApplicationEntry[]; warnings: string[] }>("list_applications", {}, signal)
    return { entries: result.applications, warnings: result.warnings }
  }, [])
  const oidc = useQuery({ key: `${key}/oidc`, load: loadOIDC, interval: 300_000 })
  const ingress = useQuery({ key: `${key}/ingress`, load: loadIngress, interval: 300_000 })
  return applicationDiscovery(oidc, ingress)
}
