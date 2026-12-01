import type { ImageUsage } from "../cluster/reports"
import { kubectlCommand, type KubeconfigConnection } from "./contexts.ts"

export type UpgradeLevel = "patch" | "minor" | "major"
export type Upgrade = { repository: string; fromTag: string; toTag: string; declaredTag?: string }
export type UpgradeOwner = { apiVersion: string; kind: string; namespace: string; name: string; uid?: string }

// Source releases provide a version hint only. Preserve the image's prefix;
// the dialog verifies that the resulting literal tag exists in the registry.
export function patchUpgrades(usages: ImageUsage[], level: UpgradeLevel = "patch", available: Record<string, string[]> = {}): Upgrade[] {
  const upgrades = new Map<string, Upgrade>()
  for (const usage of usages) {
    if (usage.finished || usage.originalImage.includes("@")) continue
    const from = /^(v?)(\d+)\.(\d+)\.(\d+)$/.exec(usage.imageInfo.tag)
    if (!from) continue
    const repository = `${usage.imageInfo.registry}/${usage.imageInfo.repository}`
    const candidates = [...(available[repository] ?? []), usage.versionStatus.latestTag ?? ""]
      .flatMap(tag => {
        const match = /^v?(\d+)\.(\d+)\.(\d+)$/.exec(tag)
        if (!match) return []
        const version = match.slice(1).map(BigInt)
        const current = from.slice(2).map(BigInt)
        const changed = version.findIndex((part, index) => part !== current[index])
        if (changed < 0 || version[changed] < current[changed]) return []
        if (level !== "major" && version[0] !== current[0]) return []
        if (level === "patch" && version[1] !== current[1]) return []
        return [{ tag: `${from[1]}${match[1]}.${match[2]}.${match[3]}`, version }]
      })
      .sort((a, b) => {
        const index = a.version.findIndex((part, i) => part !== b.version[i])
        return index < 0 ? 0 : a.version[index] > b.version[index] ? -1 : 1
      })
    if (!candidates[0]) continue
    const declaredTag = /:([^/:@]+)$/.exec(usage.originalImage)?.[1] ?? "latest"
    const upgrade: Upgrade = { repository, fromTag: usage.imageInfo.tag, toTag: candidates[0].tag, ...(declaredTag !== usage.imageInfo.tag ? { declaredTag } : {}) }
    upgrades.set(`${repository}:${declaredTag}`, upgrade)
  }
  return [...upgrades.values()]
}

export function imageOverrideManifest(upgrade: Upgrade, owner: UpgradeOwner, global = false) {
  const identity = `${global ? "*" : owner.namespace}/${owner.apiVersion}/${owner.kind}/${owner.name}/${upgrade.repository}/${upgrade.declaredTag ?? upgrade.fromTag}`
  let hash = 2166136261
  for (const char of identity) hash = Math.imul(hash ^ char.charCodeAt(0), 16777619)
  const name = `${owner.name.slice(0, 45).toLowerCase().replace(/[^a-z0-9-]/g, "-")}-image-${(hash >>> 0).toString(16)}`
  return {
    apiVersion: "codemowers.io/v1alpha1",
    kind: global ? "ClusterImageOverride" : "ImageOverride",
    metadata: { name, ...(!global ? { namespace: owner.namespace } : {}) },
    spec: {
      match: { repository: upgrade.repository, tag: { exact: upgrade.declaredTag ?? upgrade.fromTag }, owner: { apiVersion: owner.apiVersion, kind: owner.kind, name: owner.name } },
      replacement: { tag: upgrade.toTag },
    },
  }
}

export function imageOverrideCommand(upgrade: Upgrade, owner: UpgradeOwner, connection?: KubeconfigConnection, global = false): string {
  const manifest = imageOverrideManifest(upgrade, owner, global)
  const q = JSON.stringify
  const yaml = `apiVersion: ${manifest.apiVersion}
kind: ${manifest.kind}
metadata:
  name: ${q(manifest.metadata.name)}${global ? "" : `\n  namespace: ${q(owner.namespace)}`}
spec:
  match:
    repository: ${q(upgrade.repository)}
    tag:
      exact: ${q(upgrade.declaredTag ?? upgrade.fromTag)}
    owner:
      apiVersion: ${q(owner.apiVersion)}
      kind: ${q(owner.kind)}
      name: ${q(owner.name)}
  replacement:
    tag: ${q(upgrade.toTag)}`
  // A quoted heredoc keeps manifest values literal. Restarting the workload is
  // a separate decision; new Pods receive the tag at admission.
  return `${kubectlCommand("apply", connection, global ? undefined : owner.namespace)} -f - <<'EOF'\n${yaml}\nEOF`
}

const NUMBER = "(?:0|[1-9][0-9]*)"
const FLAVOR = "-[A-Za-z][A-Za-z0-9.]*(?:-[A-Za-z0-9.]+)*"
const PRERELEASE = /-(?:alpha|beta|rc|pre|preview|dev|snapshot|nightly|canary|next|edge)(?:[0-9.-]|$)/i

export type TagMatch = { semver?: string; regex?: string }

// The scraper's expansion of a semver matcher: component-wise, optionally
// v-prefixed and flavored (-alpine); "*" is any numeric version.
export function semverPattern(value: string): string {
  const body = value === "*" ? `${NUMBER}(?:\\.${NUMBER}){0,2}` : `${value.split(".").join("\\.")}(?:\\.${NUMBER}){0,${3 - value.split(".").length}}`
  return `^v?${body}(?:${FLAVOR})?$`
}

export function tagMatches(match: TagMatch, tag: string): boolean {
  if (match.semver && (PRERELEASE.test(tag) || !new RegExp(semverPattern(match.semver)).test(tag))) return false
  return !match.regex || new RegExp(match.regex).test(tag)
}

// The tag matcher a level implies for the declared tags: patch covers each
// declared minor line (3.3), minor its major line (3) and major any version
// (*). Several lines become one anchored regex of their semver expansions.
// Each matched tag keeps its own level scope, floor, prefix and flavor.
export function policyMatcher(declared: string[], level: UpgradeLevel): TagMatch | undefined {
  const lines = new Set<string>()
  for (const tag of declared) {
    const from = NUMERIC_TAG.exec(tag)
    if (!from || PRERELEASE.test(from[5] ?? "")) continue
    const parts = from.slice(2, 5).filter(Boolean)
    const keep = level === "patch" ? Math.min(2, parts.length) : level === "minor" ? 1 : 0
    lines.add(keep ? parts.slice(0, keep).join(".") : "*")
  }
  if (lines.size === 0) return undefined
  if (lines.size === 1 || lines.has("*")) return { semver: lines.has("*") ? "*" : [...lines][0] }
  return { regex: `^(?:${[...lines].sort().map(line => semverPattern(line).slice(1, -1)).join("|")})$` }
}

export type Calver = { regex: string; layout: string }
export type PolicySelection = { upgradeLevel: UpgradeLevel } | { calver: Calver }

// Calendar-versioned tag shapes the scraper can order: the named version
// capture is parsed with the Go time layout.
const CALVERS: { shape: RegExp; calver: Calver }[] = [
  { shape: /^RELEASE\.\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}Z$/, calver: { regex: "^RELEASE\\.(?<version>\\d{4}-\\d{2}-\\d{2}T\\d{2}-\\d{2}-\\d{2}Z)$", layout: "2006-01-02T15-04-05Z" } },
  { shape: /^\d{4}\.\d{2}\.\d{2}$/, calver: { regex: "^(?<version>\\d{4}\\.\\d{2}\\.\\d{2})$", layout: "2006.01.02" } },
  { shape: /^\d{4}-\d{2}-\d{2}$/, calver: { regex: "^(?<version>\\d{4}-\\d{2}-\\d{2})$", layout: "2006-01-02" } },
]

export function calverOf(tag: string): Calver | undefined {
  return CALVERS.find(({ shape }) => shape.test(tag))?.calver
}

// The newest tag of the same calendar shape at or after both the declared and
// the running release. Zero-padded dates order lexically.
export function calverTarget(declared: string, tags: string[], running?: string): string | undefined {
  const calver = calverOf(declared)
  if (!calver) return undefined
  const pattern = new RegExp(calver.regex)
  const version = (tag?: string) => tag ? pattern.exec(tag)?.groups?.version : undefined
  const floor = [version(declared), version(running)].filter((v): v is string => !!v).sort().at(-1)!
  let best: string | undefined
  for (const tag of tags) {
    const v = version(tag)
    if (v && v >= floor && (!best || v > version(best)!)) best = tag
  }
  return best
}

export function imageUpgradePolicyCommand(repository: string, matcher: TagMatch, selection: PolicySelection, namespace: string, global: boolean, minReleaseAgeHours: number, connection?: KubeconfigConnection): string {
  const q = JSON.stringify
  // One policy per repository and scope: applying another level replaces it.
  let hash = 2166136261
  for (const char of repository) hash = Math.imul(hash ^ char.charCodeAt(0), 16777619)
  const base = (repository.split("/").at(-1) ?? "image").toLowerCase().replace(/[^a-z0-9-]/g, "-").slice(0, 40)
  const name = `${base}-${(hash >>> 0).toString(16)}`
  const ordering = "calver" in selection
    ? `    calver:\n      regex: '${selection.calver.regex}'\n      layout: ${q(selection.calver.layout)}`
    : `    upgradeLevel: ${selection.upgradeLevel}`
  return `${kubectlCommand("apply", connection, global ? undefined : namespace)} -f - <<'EOF'
apiVersion: codemowers.io/v1alpha1
kind: ${global ? "ClusterImageUpgradePolicy" : "ImageUpgradePolicy"}
metadata:
  name: ${q(name)}${global ? "" : `\n  namespace: ${q(namespace)}`}
spec:
  match:
    repository: ${q(repository)}
    tag:
${[matcher.semver !== undefined ? `      semver: ${q(matcher.semver)}` : "", matcher.regex ? `      regex: '${matcher.regex}'` : ""].filter(Boolean).join("\n")}
  selection:
${ordering}
    minReleaseAge: ${q(`${minReleaseAgeHours}h`)}
EOF`
}

const NUMERIC_TAG = /^(v?)(0|[1-9]\d*)(?:\.(0|[1-9]\d*))?(?:\.(0|[1-9]\d*))?(-[A-Za-z][A-Za-z0-9.]*(?:-[A-Za-z0-9.]+)*)?$/

// A declared tag's spelling around its version: v prefix and flavor suffix.
export function tagSpelling(tag: string): { prefix: string; flavor: string } {
  const from = NUMERIC_TAG.exec(tag)
  return { prefix: from?.[1] ?? "", flavor: from?.[5] ?? "" }
}

// Mirrors the scraper's selection: only full numeric tags with the declared tag's
// v prefix are candidates; the level locks leading components (a partial
// declaration locks only those it declares), and a full declaration is a
// floor. Release quarantine is not known here; the scraper applies it.
export function policyTarget(declared: string, level: UpgradeLevel, tags: string[], running?: string): string | undefined {
  const from = NUMERIC_TAG.exec(declared)
  if (!from || PRERELEASE.test(from[5] ?? "")) return undefined
  const parts = from.slice(2, 5).filter(Boolean).map(BigInt)
  const locked = Math.min(level === "patch" ? 2 : level === "minor" ? 1 : 0, parts.length)
  let best: { tag: string; version: bigint[] } | undefined
  for (const tag of tags) {
    const to = NUMERIC_TAG.exec(tag)
    if (!to || to[1] !== from[1] || (to[5] ?? "") !== (from[5] ?? "") || !to[4]) continue
    const version = to.slice(2, 5).map(BigInt)
    if (parts.slice(0, locked).some((part, i) => part !== version[i])) continue
    if (parts.length === 3 && compareVersions(version, parts) < 0) continue
    if (!best || compareVersions(version, best.version) > 0) best = { tag, version }
  }
  // Never select below the release the container already runs.
  const current = running ? NUMERIC_TAG.exec(running) : null
  if (best && current?.[4] && current[1] === from[1] && (current[5] ?? "") === (from[5] ?? "") && compareVersions(best.version, current.slice(2, 5).map(BigInt)) < 0) return undefined
  return best?.tag
}

function compareVersions(a: bigint[], b: bigint[]): number {
  for (let i = 0; i < 3; i++) if (a[i] !== b[i]) return a[i] > b[i] ? 1 : -1
  return 0
}


// A release tag's version as plain semver MAJOR.MINOR.PATCH: any prefix such as
// v or a project name is dropped, as are prereleases and build metadata.
export function releaseSemver(tag: string): string | undefined {
  const match = /(?:^|[^0-9.])(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.exec(tag)
  return match ? `${match[1]}.${match[2]}.${match[3]}` : undefined
}
