import assert from "node:assert/strict"
import test from "node:test"
import { closestBaseStage, platformName, preferredTag, type Candidate, type Hierarchy } from "./types.ts"

test("hierarchy labels retain exact versions and platform variants", () => {
  assert.equal(preferredTag(["3.13-alpine", "3.13.5-alpine3.21", "alpine"]), "3.13.5-alpine3.21")
  assert.equal(preferredTag(["1.9.9-alpine", "1.10.1-alpine"]), "1.10.1-alpine")
  assert.equal(platformName({ os: "linux", architecture: "arm64", variant: "v8" }), "linux/arm64/v8")
  assert.equal(platformName({ os: "linux", architecture: "amd64", variant: "v3" }), "linux/amd64/v3")
})

test("closest base keeps alternatives at the deepest match and excludes the target itself", () => {
  const platform = { os: "linux", architecture: "amd64" }
  const candidate = (digest: string): Candidate => ({ repository: "docker.io/library/example", digest, tags: ["1.2.3"], platform, evidence: "diffIDs" })
  const hierarchy: Hierarchy = {
    digest: "target", platform, layerCount: 6, root: "scratch",
    stages: [
      { layerCount: 4, candidates: [candidate("parent-a"), candidate("parent-b")], truncated: true },
      { layerCount: 6, candidates: [candidate("target")], truncated: false },
      { layerCount: 1, candidates: [candidate("os")], truncated: false },
    ],
  }
  assert.deepEqual(closestBaseStage(hierarchy), hierarchy.stages[0])
  assert.equal(closestBaseStage({ ...hierarchy, stages: [hierarchy.stages[1]] }), undefined)
  assert.equal(closestBaseStage({ ...hierarchy, stages: [] }), undefined)
  assert.equal(hierarchy.stages[1].candidates.length, 1)
})
