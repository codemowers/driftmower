# Image overrides and upgrade policies

Image overrides provide a fixed tag replacement for temporary CVE mitigation
while a chart or operator still declares an older image. Upgrade policies select
eligible versions from registry evidence as the registry scraper runs. Neither
feature edits the image declared in the owning resource, and both change only the
tag: a rule names one repository, which cannot be changed after creation, and
everything it writes or applies is a plain tag within that repository.

The chart installs four APIs under `codemowers.io/v1alpha1`:

| Namespaced | Cluster-wide | Purpose |
| --- | --- | --- |
| `ImageOverride` | `ClusterImageOverride` | Fixed replacement tag, applied immediately |
| `ImageUpgradePolicy` | `ClusterImageUpgradePolicy` | Scraper-selected concrete tag and digest |

Native `MutatingAdmissionPolicy` objects apply both rule types when a Pod is
created (`imagePolicies.admission.enabled`, rendered only where the API server
serves `admissionregistration.k8s.io/v1` MutatingAdmissionPolicy). Scraper
evaluation is controlled by `imagePolicies.enabled`. Rules are created with
kubectl or a deployment tool under the author's own Kubernetes permissions;
MCP does not create them.

The dashboard offers a copyable override command when it has an upgrade
candidate, and verifies the literal registry tag for a repository that a Pod
visible to the caller in that namespace already runs. Commands include the
selected Kubernetes context and namespace.

Driftmower never changes workloads. Existing Pods keep their images until they
are recreated: run a rollout restart yourself, let Argo CD or another deployment
tool roll the workload, or use the dashboard's Restart action, which runs with
the caller's own Kubernetes permissions.

## Immediate override

```yaml
apiVersion: codemowers.io/v1alpha1
kind: ImageOverride
metadata:
  name: etherpad-security-update
  namespace: example
spec:
  match:
    repository: docker.io/etherpad/etherpad
    tag:
      exact: "3.3.7"
    owner:
      apiVersion: apps/v1
      kind: StatefulSet
      name: etherpad
  replacement:
    tag: "3.3.22"
  reason: Temporary security mitigation pending chart update
```

`replacement.tag` is a literal registry tag, not a Git release name. An image
tagged `3.3.7` can correspond to Git release `v3.3.7`; the Git prefix never
changes the image reference. Dashboard suggestions infer prefix spelling from
the current image and verify the proposed tag against the registry.

Specify `exact`, or `semver` and/or an anchored RE2 `regex`; with both, a tag
must satisfy each. `semver` is `MAJOR`, `MAJOR.MINOR`, `MAJOR.MINOR.PATCH` or
`*`, without a `v` prefix, and matches component-wise: `3` matches `3`, `3.1`,
`3.1.4`, `v3.1.4` and flavored tags such as `3.12.1-alpine` or
`3.12-slim-bookworm`, but not `30.1` or prereleases such as `3.1.4-rc1`. `*`
matches any numeric version. A broad override can replace a newer version with
an older one; use exact matching for a targeted mitigation. Overrides deliberately bypass policy age and
upgrade boundaries.

Omit `match.owner` to match the repository and tags throughout the namespace.
Use `ClusterImageOverride` and omit `metadata.namespace` for a global rule.
An owner on a global rule matches that kind and name in every namespace.

Apply the object before running `kubectl rollout restart` for a Deployment,
StatefulSet or DaemonSet. Existing Pods keep their current images until replaced.
Removing an override affects future Pod admissions; restart again to return to
the declared image or another applicable policy.

## Scraper-evaluated upgrades

The owner can declare `docker.io/etherpad/etherpad:3`. This policy resolves it
to a concrete eligible version and immutable root manifest/index digest:

```yaml
apiVersion: codemowers.io/v1alpha1
kind: ImageUpgradePolicy
metadata:
  name: etherpad
  namespace: example
spec:
  match:
    repository: docker.io/etherpad/etherpad
    tag:
      exact: "3"
    owner:
      apiVersion: apps/v1
      kind: StatefulSet
      name: etherpad
  selection:
    upgradeLevel: patch
    minReleaseAge: 168h
```

| `upgradeLevel` | Full declaration `3.3.7` can select |
| --- | --- |
| `patch` (default) | Stable `3.3.x`, at least `3.3.7` |
| `minor` | Stable `3.x.y`, at least `3.3.7` |
| `major` | Any stable version at least `3.3.7` |

Policies use the same matchers; the scraper evaluates them and records a
resolution per declared source tag. A selection keeps the declared tag's `v`
prefix and flavor suffix: `3.12.1-alpine` only moves to newer `-alpine` tags.
Matched tags without a numeric version, such as `latest`, are not sources. The level alone sets the scope; a partial declaration locks only the components it
declares. With `minor`, `:3`, `:3.3` and `3.3.7` all move to the newest eligible
`3.x.y`, which the Pod receives as that concrete tag pinned by digest. Prefixes are inferred: `:v3` selects `v3.x.y`,
while `:3` selects `3.x.y`. Prerelease and build-metadata suffixes are excluded
from numeric ordering. Semver/regex policies record a separate resolution
for each observed source tag, bounded to 1,000 source tags per policy.

`minReleaseAge` defaults to seven days (`168h`); `0s` explicitly permits immediate
eligibility. The current implementation conservatively measures from the first
successful observation of that exact tag and root digest. It retains the time
on the scraper PVC across restarts. A moved tag starts a new quarantine. Image
build time, OCI creation labels and the date encoded in a CalVer tag are not
publication evidence. Previously existing releases also wait seven days after
their first observation unless configured otherwise.

Policy repositories are added to the scraper's normal configuration. Policies
are evaluated after the repository snapshot is persisted, including recording
scrape errors as unavailable coverage. A scrape with errors, such as rate
limiting, leaves the recorded selections unchanged. Reaching the age threshold
between scrapes does not independently trigger evaluation. Without a selection
for the rule's current generation, Pods are admitted with their declared image.
Policy status contains `evaluatedAt`,
`observedGeneration`, per-source-tag `resolutions`, and a `Ready` condition.
Selections do not move backward from a previously recorded version if newer
evidence disappears; use an explicit override for an intentional rollback.

A partial tag such as `:3` or `:3.3` moves on its own, so the quarantine never
downgrades what already runs from it. The scraper reads ContainerImage objects
(from nodestatd) for root digests in use on any Node. When a release on the
partial tag's line runs and is newer than the eligible selection, it is
selected instead, with `ageBasis: running`. This floor is cluster-wide, not per
workload. Full versions such as `3.3.7` and calendar tags have no running
floor: a release another workload runs never raises them past the quarantine.
Without nodestatd there is no running floor.

When no newer release is eligible, the declared release stays and is still
pinned by digest, with `ageBasis: declared`. A partial tag is pinned to the
newest full version sharing its digest, so every matched Pod shows the
concrete release it runs.

Admission never contacts a registry or chooses a new policy version. It replaces
the declared tag with the recorded tag and pins it to the recorded digest,
keeping the reference's own spelling of the repository. Overrides use their
literal replacement tag. A container is rewritten once: when several rules match
it, the first applied wins, so avoid overlapping rules. Digest-pinned
declarations are preserved. Both regular and init containers are supported;
ephemeral-container updates are outside this CREATE-only admission. A policy
failure never blocks Pod creation.

The registry scraper only reads policies and writes their status. It has no
workload or Kubernetes Secret-read permission.

## Calendar versions

For date-based tags, supply explicit extraction and ordering instead of
`upgradeLevel`:

```yaml
selection:
  calver:
    regex: '^RELEASE\.(?P<version>\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}Z)$'
    layout: "2006-01-02T15-04-05Z"
  minReleaseAge: 168h
```

The anchored regex must contain a named `version` capture, written
`(?P<version>…)` or `(?<version>…)`. The dashboard's upgrade policy page
generates this selection for `RELEASE.<timestamp>`, `YYYY.MM.DD` and
`YYYY-MM-DD` tags. `layout` is a Go
time layout. The declaration and candidates must match the pattern; selection
compares captured dates without downgrading below the declaration. Arbitrary
tags without an explicit ordering rule remain unresolved.

## Ownership and operation

`match.owner` limits a rule to Pods of one controller. Pods of a Deployment are
matched through their ReplicaSet, named after the Deployment and the Pod's
`pod-template-hash` label; StatefulSets, DaemonSets and other controllers own
their Pods directly. Owner names are not verified identity: anyone who can
create a matching ReplicaSet in the namespace can match a Deployment rule.

Mutated Pods record their original reference, resolved reference and rule under
the `driftmower.codemowers.io/image-decisions` annotation. This is admission
evidence, not trusted image provenance.
Inventory exposes the validated original reference separately from the running
image, and Containers shows it as Declared. Subsequent mitigation commands match
that original declaration, including a partial policy tag such as `:3`, rather
than attempting to match an already rewritten Pod image.
