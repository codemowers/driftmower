import assert from "node:assert/strict"
import test from "node:test"
import { imageOverrideCommand, imageOverrideManifest, imageUpgradePolicyCommand, patchUpgrades, policyMatcher, policyTarget, releaseSemver, calverOf, calverTarget, tagMatches, tagSpelling } from "./image-upgrade.ts"
import { displayKind } from "./kind.ts"
import type { ImageUsage } from "../cluster/reports"

test("image tags retain their prefix independently of Git release tags", () => {
  const usage = (tag: string, latestTag: string, originalImage = `registry.example/app:${tag}`) => ({ originalImage, imageInfo: { registry: "registry.example", repository: "app", tag }, versionStatus: { latestTag } }) as ImageUsage
  assert.deepEqual(patchUpgrades([usage("3.3.7", "v3.3.22"), usage("3.3.7", "v3.3.22")]), [{ repository: "registry.example/app", fromTag: "3.3.7", toTag: "3.3.22" }])
  assert.equal(patchUpgrades([usage("v3.3.7", "3.3.22")])[0].toTag, "v3.3.22")
  assert.deepEqual(patchUpgrades([usage("3.3.7", "3.4.0"), usage("3.3.22", "3.3.7"), usage("3.3.7", "3.3.8-rc1"), usage("3.3.7", "3.3.8", "registry.example/app@sha256:abc")]), [])
  const next = patchUpgrades([usage("3.3.22", "v3.3.23", "registry.example/app:3")])[0]
  assert.equal(next.declaredTag, "3")
  assert.match(imageOverrideCommand(next, { apiVersion: "apps/v1", kind: "Deployment", name: "editor", namespace: "team" }), /exact: "3"/)
})

test("override commands pin both kubectl identities and default to namespace and owner", () => {
  const connection = { key: "test", name: "example", status: "available", aliases: [{ name: "example/team", namespace: "team" }] }
  const owner = { apiVersion: "apps/v1", kind: "Deployment", namespace: "team", name: "editor" }
  const upgrade = { repository: "registry.example/editor", fromTag: "3.3.7", toTag: "3.3.22" }
  const command = imageOverrideCommand(upgrade, owner, connection)
  assert.match(command, /^kubectl apply --context example\/team -f - <<'EOF'\n/)
  assert.match(command, /kind: ImageOverride/)
  assert.match(command, /namespace: "team"/)
  assert.match(command, /\nEOF$/)
  assert.doesNotMatch(command, /rollout restart/)
  assert.match(imageOverrideCommand(upgrade, owner), /--context '<context>' --namespace team/)
  const global = imageOverrideCommand(upgrade, owner, connection, true)
  assert.match(global, /kind: ClusterImageOverride/)
  assert.doesNotMatch(global, /namespace:/)
  assert.equal(imageOverrideManifest(upgrade, owner, true).metadata.name, imageOverrideManifest(upgrade, { ...owner, namespace: "other" }, true).metadata.name)
  assert.notEqual(imageOverrideManifest(upgrade, owner).metadata.name, imageOverrideManifest(upgrade, { ...owner, namespace: "other" }).metadata.name)
})

test("built-in display kinds omit API groups and custom kinds retain them", () => {
  assert.equal(displayKind("StatefulSet", "apps/v1"), "StatefulSet")
  assert.equal(displayKind("Pod", "v1"), "Pod")
  assert.equal(displayKind("Cluster", "database.example/v1"), "Cluster.database.example")
})


test("upgrade levels select the highest known stable version within their scope", () => {
  const usage = { originalImage: "registry.example/editor:v3.3.7", imageInfo: { registry: "registry.example", repository: "editor", tag: "v3.3.7" }, versionStatus: { latestTag: "v5.0.0" } } as ImageUsage
  const tags = { "registry.example/editor": ["3.3.22", "v3.3.10", "3.4.1", "3.9.0", "4.2.0", "6.0.0-rc1", "3.3.6"] }
  assert.equal(patchUpgrades([usage], "patch", tags)[0].toTag, "v3.3.22")
  assert.equal(patchUpgrades([usage], "minor", tags)[0].toTag, "v3.9.0")
  assert.equal(patchUpgrades([usage], "major", tags)[0].toTag, "v5.0.0")
  assert.deepEqual(patchUpgrades([usage], "patch"), [])
})

test("automatic policy snippets preserve context, level matcher and quarantine", () => {
  const connection = { key: "test", name: "example", status: "available", aliases: [{ name: "example/team", namespace: "team" }] }
  const matcher = policyMatcher(["3.3.7"], "minor")!
  const command = imageUpgradePolicyCommand("registry.example/editor", matcher, { upgradeLevel: "minor" }, "team", false, 168, connection)
  assert.match(command, /      semver: "3"\n/)
  assert.doesNotMatch(command, /regex:/)
  assert.match(command, /^kubectl apply --context example\/team -f - <<'EOF'\n/)
  assert.match(command, /\nEOF$/)
  assert.match(command, /kind: ImageUpgradePolicy/)
  assert.match(command, /namespace: "team"/)
  assert.match(command, /upgradeLevel: minor/)
  assert.match(command, /minReleaseAge: "168h"/)
  assert.doesNotMatch(command, /rollout|automatic/)
  const global = imageUpgradePolicyCommand("registry.example/editor", matcher, { upgradeLevel: "major" }, "team", true, 0, connection)
  assert.match(global, /kind: ClusterImageUpgradePolicy/)
  assert.doesNotMatch(global, /namespace:|--namespace/)
  assert.match(global, /minReleaseAge: "0h"/)
  assert.match(imageUpgradePolicyCommand("registry.example/editor", matcher, { upgradeLevel: "patch" }, "team", false, 168), /--context '<context>' --namespace team/)
  // One policy per repository: another level replaces it.
  const name = (c: string) => c.match(/  name: (.+)/)?.[1]
  assert.equal(name(command), name(imageUpgradePolicyCommand("registry.example/editor", policyMatcher(["3"], "patch")!, { upgradeLevel: "patch" }, "team", false, 24, connection)))
  assert.notEqual(name(command), name(imageUpgradePolicyCommand("other.example/editor", matcher, { upgradeLevel: "minor" }, "team", false, 168, connection)))
})

test("level matchers use semver lines, flavors and exclude prereleases", () => {
  assert.deepEqual(policyMatcher(["3.3.7"], "patch"), { semver: "3.3" })
  assert.deepEqual(policyMatcher(["v3.3.7", "3.3.1-alpine"], "minor"), { semver: "3" })
  assert.deepEqual(policyMatcher(["3.3.7"], "major"), { semver: "*" })
  assert.deepEqual(policyMatcher(["3"], "patch"), { semver: "3" })
  const several = policyMatcher(["3.3.7", "4.1.0"], "patch")!
  assert.ok(several.regex && !several.semver)
  assert.ok(["3.3.9", "4.1.2-alpine"].every(tag => tagMatches(several, tag)) && !tagMatches(several, "3.4.0"))
  assert.equal(policyMatcher(["latest", "3.3.0-rc1"], "patch"), undefined)
  const three = { semver: "3" }
  assert.ok(["3", "3.1", "3.1.4", "v3.1.4", "3.12.1-alpine", "3.12-slim-bookworm"].every(tag => tagMatches(three, tag)))
  assert.ok(!["30.1", "3.1.4-rc1", "3.1-beta.2", "4.0.0", "latest"].some(tag => tagMatches(three, tag)))
  assert.ok(tagMatches({ semver: "3", regex: "^v.*$" }, "v3.1") && !tagMatches({ semver: "3", regex: "^v.*$" }, "3.1"))
})

test("targets keep the declared flavor", () => {
  const tags = ["3.12.1-alpine", "3.12.4-alpine", "3.12.9", "3.12.8-bookworm", "3.12.10-rc1-alpine"]
  assert.equal(policyTarget("3.12.1-alpine", "patch", tags), "3.12.4-alpine")
  assert.equal(policyTarget("3.12.1", "patch", tags), "3.12.9")
  assert.equal(policyTarget("3.12-bookworm", "patch", tags), "3.12.8-bookworm")
  assert.deepEqual(tagSpelling("v3.12.1-alpine"), { prefix: "v", flavor: "-alpine" })
})

test("policy targets follow the scraper's level, ceiling, floor and prefix rules", () => {
  const tags = ["3.3.6", "3.3.22", "3.4.1", "3.9.0", "4.2.0", "v3.9.9", "3.10.0-rc1", "3.11", "5.0.0"]
  assert.equal(policyTarget("3.3.7", "patch", tags), "3.3.22")
  assert.equal(policyTarget("3.3.7", "minor", tags), "3.9.0")
  assert.equal(policyTarget("3.3.7", "major", tags), "5.0.0")
  assert.equal(policyTarget("3", "major", tags), "5.0.0")
  assert.equal(policyTarget("3", "minor", tags), "3.9.0")
  assert.equal(policyTarget("3.3", "minor", tags), "3.9.0")
  assert.equal(policyTarget("3.3", "patch", tags), "3.3.22")
  assert.equal(policyTarget("v3.3.7", "minor", tags), "v3.9.9")
  assert.equal(policyTarget("3.3.30", "patch", tags), undefined)
  assert.equal(policyTarget("latest", "patch", tags), undefined)
  // A container already running a newer release is never downgraded.
  assert.equal(policyTarget("3", "major", ["3.3.10"], "3.3.22"), undefined)
  assert.equal(policyTarget("3", "major", ["3.3.22"], "3.3.22"), "3.3.22")
})

test("release tags normalize to plain semver without prereleases", () => {
  assert.equal(releaseSemver("v3.3.22"), "3.3.22")
  assert.equal(releaseSemver("cert-manager-1.20.3"), "1.20.3")
  assert.equal(releaseSemver("3.3.22"), "3.3.22")
  assert.equal(releaseSemver("v3.3.22-rc1"), undefined)
  assert.equal(releaseSemver("v3.3"), undefined)
  assert.equal(releaseSemver("release-2026"), undefined)
})

test("calendar-versioned tags get a calver policy and order by date", () => {
  const tags = ["RELEASE.2026-09-16T00-00-00Z", "RELEASE.2026-10-26T00-00-00Z", "RELEASE.2026-11-12T00-00-00Z", "3.3.22"]
  const calver = calverOf("RELEASE.2026-09-16T00-00-00Z")!
  assert.equal(calver.layout, "2006-01-02T15-04-05Z")
  assert.ok(new RegExp(calver.regex).exec("RELEASE.2026-11-12T00-00-00Z")?.groups?.version === "2026-11-12T00-00-00Z")
  assert.equal(calverTarget("RELEASE.2026-09-16T00-00-00Z", tags), "RELEASE.2026-11-12T00-00-00Z")
  assert.equal(calverTarget("RELEASE.2026-09-16T00-00-00Z", tags.slice(0, 2), "RELEASE.2026-11-12T00-00-00Z"), undefined)
  assert.equal(calverOf("2026.11.12")?.layout, "2006.01.02")
  assert.equal(calverOf("3.3.22"), undefined)
  const command = imageUpgradePolicyCommand("docker.io/pgsty/silo", { regex: calver.regex }, { calver }, "minio", false, 168)
  assert.ok(command.includes(`    calver:\n      regex: '${calver.regex}'\n      layout: "2006-01-02T15-04-05Z"`))
  assert.doesNotMatch(command, /upgradeLevel/)
})
