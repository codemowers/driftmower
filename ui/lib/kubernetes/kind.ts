const BUILTIN_GROUPS = new Set(["", "v1", "core", "apps", "batch", "autoscaling", "policy", "networking.k8s.io", "storage.k8s.io", "rbac.authorization.k8s.io", "authentication.k8s.io", "authorization.k8s.io", "admissionregistration.k8s.io", "apiextensions.k8s.io", "apiregistration.k8s.io", "coordination.k8s.io", "discovery.k8s.io", "events.k8s.io", "node.k8s.io", "scheduling.k8s.io", "certificates.k8s.io", "resource.k8s.io", "flowcontrol.apiserver.k8s.io"])

export function displayKind(kind: string, apiVersion?: string): string {
  const group = apiVersion?.includes("/") ? apiVersion.split("/")[0] : apiVersion ?? ""
  return BUILTIN_GROUPS.has(group) ? kind : `${kind}.${group}`
}
