"use client"

import { useCallback, useEffect, useRef, useState } from "react"
import { ArrowUp } from "lucide-react"
import { callTool } from "@/browser/connection"
import { useQuery } from "@/lib/hooks/use-query"
import { useKubectlConnection } from "@/lib/hooks/use-kubectl"
import { useKubeconfigState } from "@/lib/kubernetes/context-state"
import { imageOverrideCommand, patchUpgrades, type Upgrade, type UpgradeOwner, type UpgradeLevel } from "@/lib/kubernetes/image-upgrade"
import type { ImageUsage } from "@/lib/cluster/reports"
import { useClusterState } from "@/lib/cluster/cluster-state"
import CommandRow from "./command-row"
import { Button } from "@/components/ui/button"

function UpgradeAction({ initialUpgrade, owner, usages }: { initialUpgrade: Upgrade; owner: UpgradeOwner; usages: ImageUsage[] }) {
  const [level, setLevel] = useState<UpgradeLevel>(() => {
    const from = initialUpgrade.fromTag.replace(/^v/, "").split(".")
    const to = initialUpgrade.toTag.replace(/^v/, "").split(".")
    return from[0] !== to[0] ? "major" : from[1] !== to[1] ? "minor" : "patch"
  })
  const available = useClusterState(s => s.data?.report.availableTagsMap)
  const upgrade = patchUpgrades(usages, level, available).find(candidate => candidate.repository === initialUpgrade.repository && (candidate.declaredTag ?? candidate.fromTag) === (initialUpgrade.declaredTag ?? initialUpgrade.fromTag))
    ?? initialUpgrade
  const [open, setOpen] = useState(false)
  const [global, setGlobal] = useState(false)
  const dialog = useRef<HTMLDialogElement>(null)
  const connection = useKubectlConnection()
  const endpoint = useKubeconfigState(s => s.endpoint)
  const load = useCallback((signal: AbortSignal) => callTool<{ tag: string; digest: string }>("verify_image_upgrade", { namespace: owner.namespace, repository: upgrade.repository, tag: upgrade.toTag }, signal), [owner.namespace, upgrade.repository, upgrade.toTag])
  const query = useQuery({ key: open ? JSON.stringify([endpoint, owner.namespace, owner.name, upgrade]) : null, load, keepDataOnError: false })
  useEffect(() => {
    if (open) dialog.current?.showModal()
    else dialog.current?.close()
  }, [open])
  return <>
    <Button variant="outline" onClick={() => setOpen(true)}><ArrowUp aria-hidden />Upgrade…</Button>
    <dialog ref={dialog} onCancel={() => setOpen(false)} onClose={() => setOpen(false)} className="m-auto w-full max-w-3xl rounded-xl border border-gray-200 bg-white p-6 text-foreground backdrop:bg-black/30">
      <div className="flex flex-col gap-4">
        <h2 className="text-xl font-semibold">Upgrade to {upgrade.toTag}</h2>
        <label className="flex items-center gap-2 text-sm">Upgrade level
          <select aria-label="Upgrade level" value={level} onChange={event => setLevel(event.target.value as UpgradeLevel)} className="rounded-md border border-gray-300 bg-white px-3 py-2">
            {(["patch", "minor", "major"] as const).map(value => <option key={value} value={value} disabled={!patchUpgrades(usages, value, available).some(candidate => candidate.repository === initialUpgrade.repository && (candidate.declaredTag ?? candidate.fromTag) === (initialUpgrade.declaredTag ?? initialUpgrade.fromTag))}>{value[0].toUpperCase() + value.slice(1)}</option>)}
          </select>
        </label>
        <p className="break-all font-mono text-sm">{upgrade.repository}: {upgrade.fromTag} → {upgrade.toTag}</p>
        <p className="text-sm text-muted-foreground">Apply this image override for {owner.name}: only the tag changes, within the same repository, and the declared image stays in Helm or the owning resource. New Pods receive the replacement tag at admission; existing Pods change only when the workload is restarted. This explicit override bypasses the policy release quarantine.</p>
        <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={global} onChange={event => setGlobal(event.target.checked)} />Apply across namespaces to owners with this kind and name</label>
        {query.loading && <p className="text-sm text-muted-foreground">Verifying registry tag…</p>}
        {query.error && <p role="alert" className="text-sm text-status-major-label">Cannot verify registry tag: {query.error}</p>}
        <CommandRow label="upgrade" value={imageOverrideCommand(upgrade, owner, connection, global)} />
        {query.data && <p className="text-sm text-muted-foreground">Registry tag {query.data.tag} exists ({query.data.digest}).</p>}
        <div className="flex justify-end"><Button variant="outline" onClick={() => setOpen(false)}>Close</Button></div>
      </div>
    </dialog>
  </>
}

export default function ImageUpgradeActions({ usages, owner }: { usages: ImageUsage[]; owner: UpgradeOwner }) {
  const available = useClusterState(s => s.data?.report.availableTagsMap)
  // Open the dialog for any known newer version, even when only minor/major upgrades exist.
  const candidates = patchUpgrades(usages, "major", available)
  return candidates.map(upgrade => <UpgradeAction key={`${upgrade.repository}:${upgrade.declaredTag ?? upgrade.fromTag}`} initialUpgrade={patchUpgrades(usages, "patch", available).find(candidate => candidate.repository === upgrade.repository && (candidate.declaredTag ?? candidate.fromTag) === (upgrade.declaredTag ?? upgrade.fromTag)) ?? upgrade} usages={usages} owner={owner} />)
}
