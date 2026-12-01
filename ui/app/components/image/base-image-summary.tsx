"use client"

import { useRegistryQuery } from "@/lib/features/base-images/use-registry-query"
import { closestBaseStage, platformName, preferredTag, type HierarchyResult, type Target } from "@/lib/features/base-images/types"

export default function BaseImageSummary({ images, declared }: { images: Target[]; declared?: string }) {
  const unique = [...new Map(images.map(image => [image.digest + platformName(image.platform), image])).values()]
  const result = useRegistryQuery<HierarchyResult>("get_base_image_hierarchy", { images: unique }, unique.length > 0)

  return <div className="space-y-2">
    {unique.length === 0
      ? <p className="font-sans text-xs text-muted-foreground">Ordered image layers unavailable.</p>
      : result?.error
        ? <p role="alert" className="font-sans text-xs text-status-major-label">Base image catalog unavailable: {result.error}</p>
        : !result?.data
          ? <p className="font-sans text-xs text-muted-foreground">Looking up base image…</p>
          : <>
            {result.data.hierarchies.map(hierarchy => {
              const stage = closestBaseStage(hierarchy)
              return <div key={hierarchy.digest + platformName(hierarchy.platform)}>
                {unique.length > 1 && <p className="mb-1 text-xs text-muted-foreground">{platformName(hierarchy.platform)}</p>}
                {stage ? <>
                  {stage.candidates.map(candidate => <p key={candidate.repository + candidate.digest} className="break-all text-xs" title={`${candidate.repository}@${candidate.digest}\n${candidate.evidence}`}>
                    {candidate.repository.replace(/^docker\.io\/library\//, "")}:{preferredTag(candidate.tags)}
                  </p>)}
                  <p className="mt-1 font-sans text-xs text-muted-foreground">Closest matched ancestor · {stage.layerCount} layers{stage.candidates.length > 1 ? " · alternative matches" : ""}{stage.truncated ? " · additional matches omitted" : ""}</p>
                </> : <p className="font-sans text-xs text-muted-foreground">No base image indexed for this layer chain.</p>}
              </div>
            })}
            {result.data.warnings?.map(warning => <p key={warning} className="font-sans text-xs text-muted-foreground">{warning}</p>)}
          </>}
    {declared && <p className="break-all text-xs"><span className="font-sans text-muted-foreground">Declared: </span>{declared}</p>}
  </div>
}
