package imagepolicy

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/codemowers/driftmower/internal/registry"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Numeric tags with an optional flavor suffix such as -alpine or -bookworm.
// Prerelease suffixes and build metadata are excluded. Prefix and flavor
// spelling belong to the registry: a selection keeps both.
var numericTag = regexp.MustCompile(`^(v?)(0|[1-9][0-9]*)(?:\.(0|[1-9][0-9]*))?(?:\.(0|[1-9][0-9]*))?(` + flavorSuffix + `)?$`)

const flavorSuffix = `-[A-Za-z][A-Za-z0-9.]*(?:-[A-Za-z0-9.]+)*`

var prereleaseSuffix = regexp.MustCompile(`(?i)-(?:alpha|beta|rc|pre|preview|dev|snapshot|nightly|canary|next|edge)(?:[0-9.-]|$)`)

// IsPrerelease reports a prerelease marker in a tag's suffix, which a semver
// matcher and version selection never accept.
func IsPrerelease(tag string) bool { return prereleaseSuffix.MatchString(tag) }

type version struct {
	prefix string
	flavor string
	parts  []uint64
}

func parseVersion(tag string) (version, bool) {
	m := numericTag.FindStringSubmatch(tag)
	if m == nil || IsPrerelease(m[5]) {
		return version{}, false
	}
	v := version{prefix: m[1], flavor: m[5]}
	for _, p := range m[2:5] {
		if p != "" {
			n, err := strconv.ParseUint(p, 10, 64)
			if err != nil {
				return version{}, false
			}
			v.parts = append(v.parts, n)
		}
	}
	return v, true
}
func compare(a, b version) int {
	for i := range 3 {
		if a.parts[i] < b.parts[i] {
			return -1
		}
		if a.parts[i] > b.parts[i] {
			return 1
		}
	}
	return 0
}
func accepts(source, target, level string, calver *Calver) (bool, error) {
	if calver != nil {
		re, err := regexp.Compile(calver.Regex)
		if err != nil || !strings.HasPrefix(calver.Regex, "^") || !strings.HasSuffix(calver.Regex, "$") {
			return false, fmt.Errorf("calver regex must be valid and anchored")
		}
		idx := re.SubexpIndex("version")
		if idx < 0 {
			return false, fmt.Errorf("calver regex requires a named version capture")
		}
		a, b := re.FindStringSubmatch(source), re.FindStringSubmatch(target)
		if a == nil || b == nil {
			return false, nil
		}
		at, err := time.Parse(calver.Layout, a[idx])
		if err != nil {
			return false, fmt.Errorf("source calver: %w", err)
		}
		bt, err := time.Parse(calver.Layout, b[idx])
		if err != nil {
			return false, fmt.Errorf("target calver: %w", err)
		}
		return !bt.Before(at), nil
	}
	a, ok := parseVersion(source)
	if !ok {
		return false, fmt.Errorf("source tag %q requires an explicit calver rule", source)
	}
	b, ok := parseVersion(target)
	if !ok || len(b.parts) != 3 || a.prefix != b.prefix || a.flavor != b.flavor {
		return false, nil
	}
	if level == "" {
		level = "patch"
	}
	locked := 0
	switch level {
	case "patch":
		locked = 2
	case "minor":
		locked = 1
	case "major":
	default:
		return false, fmt.Errorf("unknown upgradeLevel %q", level)
	}
	// The level alone sets the scope: with minor, :3, :3.3 and 3.3.7 all move
	// to the newest 3.x.y. A partial tag locks only the components it declares.
	for i := 0; i < min(locked, len(a.parts)); i++ {
		if a.parts[i] != b.parts[i] {
			return false, nil
		}
	}
	if len(a.parts) == 3 && compare(b, a) < 0 {
		return false, nil
	}
	return true, nil
}

// declaredRelease is the release a declared tag currently points to: the tag
// itself, or for a partial tag such as :3 the newest full version with the
// same digest, prefix and flavor, so the Pod shows a concrete version.
func declaredRelease(repo *registry.Repository, source string) string {
	obs, ok := repo.TagObservations[source]
	if !ok || !digestPattern.MatchString(obs.Digest) || obs.FirstObservedAt.IsZero() {
		return ""
	}
	if !partialVersion(source) {
		return source
	}
	declared, _ := parseVersion(source)
	best := source
	for tag, other := range repo.TagObservations {
		v, ok := parseVersion(tag)
		if other.Digest != obs.Digest || !ok || len(v.parts) != 3 || v.prefix != declared.prefix || v.flavor != declared.flavor {
			continue
		}
		if best == source || newer(tag, best, nil) {
			best = tag
		}
	}
	return best
}

// partialVersion reports a numeric tag with fewer than three components.
func partialVersion(tag string) bool {
	v, ok := parseVersion(tag)
	return ok && len(v.parts) < 3
}

// runningFloor is the newest release on the source's version line (semver) or
// calendar shape (calver) whose root digest runs in the cluster. A selection
// never goes below it, so restarting a workload never downgrades it.
func runningFloor(repo *registry.Repository, source string, selection *Selection, running map[string]bool) string {
	var floor string
	for tag, obs := range repo.TagObservations {
		if !running[obs.Digest] {
			continue
		}
		if selection.Calver == nil {
			if v, ok := parseVersion(tag); !ok || len(v.parts) != 3 {
				continue
			}
		}
		if ok, err := accepts(source, tag, selection.UpgradeLevel, selection.Calver); err != nil || !ok {
			continue
		}
		if floor == "" || newer(tag, floor, selection.Calver) {
			floor = tag
		}
	}
	return floor
}

// newer reports whether tag a orders after tag b.
func newer(a, b string, calver *Calver) bool {
	if calver != nil {
		after, err := accepts(b, a, "", calver)
		return err == nil && after && a != b
	}
	av, aok := parseVersion(a)
	bv, bok := parseVersion(b)
	return aok && bok && compare(av, bv) > 0
}

// Evaluate runs only on retained, successfully scraped registry evidence.
// FirstObservedAt is per tag AND immutable top-level manifest/index digest.
// Config creation and Git release spelling never establish publication age.
// running holds the root digests of images that run in the cluster.
func Evaluate(rule Rule, repo *registry.Repository, now time.Time, running map[string]bool) (map[string]Resolution, error) {
	if err := Validate(rule); err != nil {
		return nil, err
	}
	if rule.Spec.Selection == nil {
		return nil, fmt.Errorf("selection is required")
	}
	selection := rule.Spec.Selection
	age, err := selection.MinAge()
	if err != nil {
		return nil, err
	}
	if repo == nil || len(repo.Errors) > 0 {
		return nil, fmt.Errorf("repository has no successful current scrape")
	}
	sources := []string{}
	if rule.Spec.Match.Tag.Exact != "" {
		sources = append(sources, rule.Spec.Match.Tag.Exact)
	} else {
		for tag := range repo.TagObservations {
			if !tagPattern.MatchString(tag) {
				continue
			}
			yes, err := rule.Spec.Match.Tag.Matches(tag)
			if err != nil {
				return nil, err
			}
			if yes {
				sources = append(sources, tag)
			}
		}
	}
	if len(sources) > 1000 {
		return nil, fmt.Errorf("matcher exceeds 1000 source tags; narrow the policy")
	}
	out := map[string]Resolution{}
	tags := slices.Sorted(maps.Keys(repo.TagObservations))
	for _, source := range sources {
		// A semver or regex matcher can also match tags without a numeric
		// version, such as latest; only an exact declaration must be orderable.
		if _, ok := parseVersion(source); !ok && selection.Calver == nil && rule.Spec.Match.Tag.Exact == "" {
			continue
		}
		var best string
		for _, tag := range tags {
			obs := repo.TagObservations[tag]
			if !tagPattern.MatchString(tag) || !digestPattern.MatchString(obs.Digest) || obs.FirstObservedAt.IsZero() || obs.FirstObservedAt.After(now) || obs.FirstObservedAt.Add(age).After(now) || obs.Digest == "" {
				continue
			}
			yes, err := accepts(source, tag, selection.UpgradeLevel, selection.Calver)
			if err != nil {
				return nil, err
			}
			if !yes {
				continue
			}
			if best != "" {
				if selection.Calver != nil {
					newer, err := accepts(best, tag, "", selection.Calver)
					if err != nil {
						return nil, err
					}
					if !newer {
						continue
					}
				} else {
					a, _ := parseVersion(tag)
					b, _ := parseVersion(best)
					if compare(a, b) <= 0 {
						continue
					}
				}
			}
			best = tag
		}
		// A partial tag (:3, :3.3) moves on its own: restarting a workload
		// without a policy pulls its newest release. A running release on its
		// line newer than the eligible selection is kept, pinned, so the
		// quarantine never downgrades it. Full versions and calendar tags have
		// no floor: another workload's release never raises them.
		basis := "firstObserved"
		if partialVersion(source) {
			if floor := runningFloor(repo, source, selection, running); floor != "" && (best == "" || newer(floor, best, selection.Calver)) {
				best, basis = floor, "running"
			}
		}
		// Without an eligible or running release the declared one stays, still
		// pinned by digest, so every matched Pod shows the release it runs.
		if best == "" {
			best, basis = declaredRelease(repo, source), "declared"
		}
		if best == "" {
			continue
		}
		floor := rule.Status.HighWatermarks[source]
		if floor == "" && rule.Status.ObservedGeneration == rule.Generation {
			floor = rule.Status.Resolutions[source].Tag
		}
		if floor != "" {
			forward, err := accepts(floor, best, "major", selection.Calver)
			if err != nil {
				return nil, err
			}
			if !forward {
				continue
			}
		}
		obs := repo.TagObservations[best]
		eligible := obs.FirstObservedAt.Add(age)
		if basis != "firstObserved" {
			eligible = obs.FirstObservedAt
		}
		out[source] = Resolution{Tag: best, Digest: obs.Digest, FirstObservedAt: metav1.NewTime(obs.FirstObservedAt), EligibleAt: metav1.NewTime(eligible), AgeBasis: basis}
	}
	return out, nil
}
