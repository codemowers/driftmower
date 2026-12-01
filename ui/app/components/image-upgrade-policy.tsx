"use client"

import { useState } from "react"
import type { ImageUsage } from "@/lib/cluster/reports"
import { useClusterState } from "@/lib/cluster/cluster-state"
import { useKubectlConnection } from "@/lib/hooks/use-kubectl"
import { useRegistryQuery } from "@/lib/features/base-images/use-registry-query"
import { useSourceReleases } from "./image/source-findings"
import { calverOf, calverTarget, imageUpgradePolicyCommand, policyMatcher, policyTarget, releaseSemver, tagMatches, tagSpelling, type PolicySelection, type TagMatch, type UpgradeLevel } from "@/lib/kubernetes/image-upgrade"
import { relativeTimeFromNow } from "@/lib/utils/format-time"
import Card from "./layout/card"
import CommandRow from "./command-row"

type Observations = { tagObservations?: Record<string, { digest: string; firstObservedAt: string }> }

const LEVELS: { level: UpgradeLevel; label: string }[] = [
  { level: "patch", label: "Patch releases" },
  { level: "minor", label: "Minor releases" },
  { level: "major", label: "Any newer version" },
]
const QUARANTINES = [{ hours: 0, label: "None" }, { hours: 24, label: "24h" }, { hours: 48, label: "48h" }, { hours: 72, label: "72h" }, { hours: 168, label: "1 week" }, { hours: 336, label: "2 weeks" }, { hours: 720, label: "1 month" }]
const HOUR_MS = 60 * 60 * 1000

const declaredTag = (usage: ImageUsage) => usage.originalImage.includes("@") ? undefined : /:([^/:@]+)$/.exec(usage.originalImage)?.[1] ?? "latest"

// One policy per repository and scope. The preview applies the quarantine to
// the scraper's first observation of each release and never goes below what a
// container already runs; the scraper makes the final selection.
export default function ImageUpgradePolicy({ repository, usages }: { repository: string; usages: ImageUsage[] }) {
  const running = usages.filter(usage => !usage.finished)
  const namespaces = [...new Set(running.map(usage => usage.namespace))].sort()
  const [scope, setScope] = useState("")
  const [level, setLevel] = useState<UpgradeLevel>("patch")
  const [hours, setHours] = useState(168)
  const [now] = useState(() => Date.now())
  const connection = useKubectlConnection()
  const known = useClusterState(s => s.data?.report.availableTagsMap?.[repository])
  const scraped = useRegistryQuery<Observations>("get_base_image_repository", { repository })
  const releases = useSourceReleases(usages[0])
  const observations = scraped?.data?.tagObservations
  const global = scope === ""
  const inScope = running.filter(usage => global || usage.namespace === scope)
  const declared = [...new Set(inScope.map(declaredTag).filter((tag): tag is string => !!tag))].sort()
  // Calendar-versioned declarations of one shape are ordered by date; patch,
  // minor and major apply to numeric versions.
  const calvers = [...new Set(declared.map(tag => calverOf(tag)))]
  const calver = calvers.length === 1 ? calvers[0] : undefined
  const matcher: TagMatch | undefined = calver ? { regex: calver.regex } : policyMatcher(declared, level)
  const selection: PolicySelection = calver ? { calver } : { upgradeLevel: level }
  const affected = [...new Map(inScope.filter(usage => { const tag = declaredTag(usage); return !!tag && !!matcher && tagMatches(matcher, tag) })
    .map(usage => [`${usage.namespace}/${usage.workloadRootInfo?.name ?? usage.controllerName}/${usage.containerName}`, usage])).entries()]
  const pinned = inScope.filter(usage => !declaredTag(usage)).length
  // Candidate releases with their age. The scraper's registry tags are image
  // tags as published. Without them, changelog releases count as plain semver
  // versions, spelled with each declared image tag's own v prefix.
  const cutoff = now - hours * HOUR_MS
  const ageBasis = observations ? "scraper" : (releases ?? []).some(release => release.published) ? "releases" : "unknown"
  const released = new Map<string, number | undefined>()
  if (observations) {
    for (const [tag, observed] of Object.entries(observations)) released.set(tag, Date.parse(observed.firstObservedAt))
  } else {
    // Calendar tags are spelled alike in releases and images; semver releases
    // are normalized and later spelled like each image tag.
    const normalize = (tag: string) => calver ? (new RegExp(calver.regex).test(tag) ? tag : undefined) : releaseSemver(tag)
    for (const release of releases ?? []) {
      const version = normalize(release.tag)
      if (version) released.set(version, release.published ? Date.parse(release.published) : undefined)
    }
    for (const tag of [...(known ?? []), ...running.map(usage => usage.versionStatus.latestTag ?? "")]) {
      const version = normalize(tag)
      if (version && !released.has(version)) released.set(version, undefined)
    }
  }
  // Changelog versions are spelled like the declared image tag: v prefix and flavor.
  const spell = (versions: string[], declared: string) => {
    if (observations || calver) return versions
    const { prefix, flavor } = tagSpelling(declared)
    return versions.map(version => prefix + version + flavor)
  }
  const pick = (tag: string, tags: string[], runningTag?: string) => calver ? calverTarget(tag, tags, runningTag) : policyTarget(tag, level, tags, runningTag)
  const isEligible = (tag: string) => hours === 0 || ageBasis === "unknown" || (released.get(tag) ?? Infinity) <= cutoff
  const all = [...released.keys()]
  const eligible = all.filter(isEligible)
  type Change = { key: string; running: string; target?: string; reason: string; pending?: string; workloads: string[] }
  const grouped = new Map<string, Change>()
  for (const [, usage] of affected) {
    const tag = declaredTag(usage)!
    const runningTag = usage.imageInfo.tag || tag
    const selected = pick(tag, spell(eligible, tag), usage.imageInfo.tag)
    const newest = pick(tag, spell(all, tag), usage.imageInfo.tag)
    const target = selected && selected !== runningTag ? `${repository}:${selected}` : undefined
    const reason = selected ? `stays on ${selected}, pinned by digest` : "stays on the declared release, pinned by digest: no eligible newer release"
    const releasedAt = newest ? released.get(observations || calver ? newest : newest.slice(tagSpelling(newest).prefix.length, newest.length - tagSpelling(newest).flavor.length)) : undefined
    const pending = newest && newest !== selected && releasedAt !== undefined
      ? `${newest} becomes eligible ${relativeTimeFromNow(new Date(releasedAt + hours * HOUR_MS).toISOString(), now)}`
      : undefined
    const runningImage = `${repository}:${runningTag}`
    const key = `${runningImage}\u0000${target ?? reason}\u0000${pending ?? ""}`
    const workload = `${usage.workloadRootInfo?.kind ?? usage.controllerKind} ${usage.namespace}/${usage.workloadRootInfo?.name ?? usage.controllerName}`
    const change = grouped.get(key) ?? { key, running: runningImage, target, reason, pending, workloads: [] }
    if (!change.workloads.includes(workload)) change.workloads.push(workload)
    grouped.set(key, change)
  }
  const changes = [...grouped.values()].sort((a, b) => a.running.localeCompare(b.running, undefined, { numeric: true }))


  return <>
    <Card title="Policy">
      <div className="flex flex-col gap-4">
        <p className="text-sm text-muted-foreground">
          The registry scraper selects releases first observed at least the quarantine ago, and only the tag changes. A container never moves below the release it runs. New Pods receive the selection pinned by digest, even when the tag stays the same; existing Pods change at their next restart.
        </p>
        <div className="flex flex-wrap items-center gap-4 text-sm">
          {calver
            ? <span className="text-muted-foreground">Calendar versions: the newest eligible release by date</span>
            : <label className="flex items-center gap-2">Upgrade level
              <select aria-label="Upgrade level" value={level} onChange={event => setLevel(event.target.value as UpgradeLevel)} className="rounded-md border border-gray-300 bg-white px-3 py-2">
                {LEVELS.map(({ level, label }) => <option key={level} value={level}>{label}</option>)}
              </select>
            </label>}
          <label className="flex items-center gap-2">Applies to
            <select aria-label="Policy scope" value={scope} onChange={event => setScope(event.target.value)} className="rounded-md border border-gray-300 bg-white px-3 py-2">
              <option value="">All namespaces</option>
              {namespaces.map(namespace => <option key={namespace} value={namespace}>Namespace {namespace}</option>)}
            </select>
          </label>
          <label className="flex items-center gap-2">Release quarantine
            <select aria-label="Release quarantine" value={hours} onChange={event => setHours(Number(event.target.value))} className="rounded-md border border-gray-300 bg-white px-3 py-2">
              {QUARANTINES.map(({ hours, label }) => <option key={hours} value={hours}>{label}</option>)}
            </select>
          </label>
        </div>
        {matcher && <CommandRow value={imageUpgradePolicyCommand(repository, matcher, selection, scope, global, hours, connection)} />}
        {!matcher && <p className="text-sm text-muted-foreground">No running container in this scope declares a numeric or calendar-versioned tag of this repository.</p>}
      </div>
    </Card>

    {matcher && <Card flush title="How images would change" meta={affected.length === 1 ? "1 container" : `${affected.length} containers`}>
      {ageBasis !== "scraper" && <p className="border-b px-5 py-3 text-sm text-muted-foreground">{ageBasis === "releases"
        ? "Release ages come from the source repository's release dates until the registry scraper observes this repository, which starts once the policy exists. The scraper's own first observation decides."
        : "Release ages are unknown until the registry scraper observes this repository, which starts once the policy exists, so the quarantine is not reflected below."}</p>}
      {pinned > 0 && <p className="border-b px-5 py-3 text-sm text-muted-foreground">{pinned === 1 ? "1 container declares" : `${pinned} containers declare`} a digest-pinned image, which policies never change.</p>}
      <ul className="divide-y">
        {changes.map(change => <li key={change.key} className="flex flex-col gap-1 px-5 py-2.5 text-xs">
          <span className="flex flex-wrap items-baseline gap-x-2 font-mono">
            <span className="break-all">{change.running}</span>
            <span aria-hidden>→</span>
            {change.target ? <span className="break-all text-status-ok-label">{change.target}</span> : <span className="font-sans text-muted-foreground">{change.reason}</span>}
          </span>
          {change.pending && <span className="text-muted-foreground">Quarantine: {change.pending}</span>}
          <span className="text-muted-foreground">
            {change.workloads.slice(0, 3).join(", ")}{change.workloads.length > 3 ? ` and ${change.workloads.length - 3} more` : ""}
          </span>
        </li>)}
      </ul>
    </Card>}
  </>
}
