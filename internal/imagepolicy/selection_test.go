package imagepolicy

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/codemowers/driftmower/internal/registry"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func policy(tag string) Rule {
	return Rule{TypeMeta: metav1.TypeMeta{Kind: "ImageUpgradePolicy"}, ObjectMeta: metav1.ObjectMeta{Name: "editor", Namespace: "team", Generation: 1}, Spec: Spec{Match: Match{Repository: "registry.example/editor", Tag: TagMatcher{Exact: tag}}, Selection: &Selection{}}}
}

func TestUpgradeBoundaries(t *testing.T) {
	for _, tt := range []struct {
		source, target, level string
		want                  bool
	}{
		{"3.3.7", "3.3.22", "patch", true}, {"3.3.7", "3.4.0", "patch", false},
		{"3.3.7", "3.4.0", "minor", true}, {"3.3.7", "4.0.0", "minor", false},
		{"3.3.7", "4.0.0", "major", true}, {"3.3.7", "3.3.6", "major", false},
		{"3", "3.9.2", "patch", true}, {"3", "3.9.2", "minor", true}, {"3", "4.0.0", "minor", false}, {"3", "4.0.0", "major", true},
		{"3.3", "3.3.22", "patch", true}, {"3.3", "3.4.0", "patch", false}, {"3.3", "3.9.0", "minor", true}, {"3.3", "4.0.0", "minor", false},
		{"v3.3.7", "v3.3.22", "patch", true}, {"v3.3.7", "3.3.22", "patch", false},
		{"3.3.7", "v3.3.22", "patch", false}, {"3.3.7", "3.3.22-rc1", "patch", false},
		{"3.3.7", "3.3.22-alpine", "patch", false},
	} {
		t.Run(tt.source+"/"+tt.target+"/"+tt.level, func(t *testing.T) {
			got, err := accepts(tt.source, tt.target, tt.level, nil)
			if err != nil || got != tt.want {
				t.Fatalf("got %v, %v; want %v", got, err, tt.want)
			}
		})
	}
}

func TestSelectionAgeAndPersistenceEvidence(t *testing.T) {
	now := time.Date(2026, 1, 20, 0, 0, 0, 0, time.UTC)
	digest := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	repo := &registry.Repository{TagObservations: map[string]registry.TagObservation{
		"3.3.7":   {Digest: digest("7"), FirstObservedAt: now.Add(-30 * 24 * time.Hour)},
		"3.3.22":  {Digest: digest("a"), FirstObservedAt: now.Add(-7 * 24 * time.Hour)},
		"3.3.23":  {Digest: digest("c"), FirstObservedAt: now.Add(-7*24*time.Hour + time.Second)},
		"v3.3.99": {Digest: digest("9"), FirstObservedAt: now.Add(-30 * 24 * time.Hour)},
	}}
	rule := policy("3.3.7")
	out, err := Evaluate(rule, repo, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := out["3.3.7"]; got.Tag != "3.3.22" || got.AgeBasis != "firstObserved" || !got.EligibleAt.Time.Equal(now) {
		t.Fatalf("selection: %+v", got)
	}
	// A new digest at the same tag restarts quarantine, regardless of build age.
	repo.TagObservations["3.3.22"] = registry.TagObservation{Digest: digest("b"), FirstObservedAt: now}
	out, err = Evaluate(rule, repo, now, nil)
	if err != nil || out["3.3.7"].Tag != "3.3.7" {
		t.Fatalf("moved tag: %+v, %v", out, err)
	}
	rule.Spec.Selection.MinReleaseAge = "0s"
	out, err = Evaluate(rule, repo, now, nil)
	if err != nil || out["3.3.7"].Tag != "3.3.23" {
		t.Fatalf("zero quarantine: %+v, %v", out, err)
	}
	repo.Errors = []string{"upstream unavailable"}
	if _, err = Evaluate(rule, repo, now, nil); err == nil {
		t.Fatal("failed scrape must remain unknown")
	}
}

func TestQuarantineNeverDowngradesRunningReleases(t *testing.T) {
	now := time.Date(2026, 1, 20, 0, 0, 0, 0, time.UTC)
	digest := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	repo := &registry.Repository{TagObservations: map[string]registry.TagObservation{
		"3.3.10": {Digest: digest("a"), FirstObservedAt: now.Add(-30 * 24 * time.Hour)},
		"3.3.21": {Digest: digest("c"), FirstObservedAt: now.Add(-2 * 24 * time.Hour)},
		// :3 moved to a release still in quarantine.
		"3.3.22": {Digest: digest("b"), FirstObservedAt: now.Add(-24 * time.Hour)},
		"3":      {Digest: digest("b"), FirstObservedAt: now.Add(-24 * time.Hour)},
		"4.0.0":  {Digest: digest("d"), FirstObservedAt: now.Add(-24 * time.Hour)},
	}}
	// Nothing newer runs: the quarantine selects the eligible release, even
	// though :3 itself already points at 3.3.22.
	out, err := Evaluate(policy("3"), repo, now, nil)
	if err != nil || out["3"].Tag != "3.3.10" || out["3"].AgeBasis != "firstObserved" {
		t.Fatalf("quarantined :3: %+v, %v", out, err)
	}
	// A workload already runs 3.3.21: it is kept rather than downgraded.
	out, err = Evaluate(policy("3"), repo, now, map[string]bool{digest("c"): true})
	if err != nil || out["3"].Tag != "3.3.21" || out["3"].AgeBasis != "running" || out["3"].Digest != digest("c") {
		t.Fatalf("running floor: %+v, %v", out, err)
	}
	// A running release outside the source's line (4.0.0 for :3) is no floor.
	out, err = Evaluate(policy("3"), repo, now, map[string]bool{digest("d"): true})
	if err != nil || out["3"].Tag != "3.3.10" {
		t.Fatalf("other line: %+v, %v", out, err)
	}
	// Without an eligible newer release the declared release stays, pinned.
	fresh := &registry.Repository{TagObservations: map[string]registry.TagObservation{
		"3.3.21": {Digest: digest("c"), FirstObservedAt: now.Add(-2 * 24 * time.Hour)},
		"3.3.22": {Digest: digest("b"), FirstObservedAt: now.Add(-24 * time.Hour)},
		"3":      {Digest: digest("b"), FirstObservedAt: now.Add(-24 * time.Hour)},
	}}
	out, err = Evaluate(policy("3.3.21"), fresh, now, nil)
	if err != nil || out["3.3.21"].Tag != "3.3.21" || out["3.3.21"].Digest != digest("c") || out["3.3.21"].AgeBasis != "declared" {
		t.Fatalf("declared full version: %+v, %v", out, err)
	}
	// A partial tag is pinned to the concrete version it points to.
	out, err = Evaluate(policy("3"), fresh, now, nil)
	if err != nil || out["3"].Tag != "3.3.22" || out["3"].Digest != digest("b") || out["3"].AgeBasis != "declared" {
		t.Fatalf("declared partial tag: %+v, %v", out, err)
	}
	// A full version is never raised by a release another workload runs.
	out, err = Evaluate(policy("3.3.7"), repo, now, map[string]bool{digest("c"): true})
	if err != nil || out["3.3.7"].Tag != "3.3.10" || out["3.3.7"].AgeBasis != "firstObserved" {
		t.Fatalf("full version floor: %+v, %v", out, err)
	}
}

func TestRunningDigestsComeFromContainerImagesInUse(t *testing.T) {
	image := func(name, digest string, unused bool) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{"apiVersion": Group + "/v1alpha1", "kind": "ContainerImage", "metadata": map[string]any{"name": name},
			"repoDigests": []any{"etherpad/etherpad@" + digest}, "status": map[string]any{"unused": unused}}}
	}
	controller := Controller{Dynamic: fakeClient(image("a", "sha256:aa", false), image("b", "sha256:bb", true))}
	running := controller.runningDigests(context.Background())
	if !running["docker.io/etherpad/etherpad@sha256:aa"] || running["docker.io/etherpad/etherpad@sha256:bb"] {
		t.Fatalf("running digests: %v", running)
	}
}

func TestFlavoredTagsUpgradeWithinTheirFlavor(t *testing.T) {
	now := time.Now().UTC()
	repo := &registry.Repository{TagObservations: map[string]registry.TagObservation{}}
	for i, tag := range []string{"3.12.1-alpine", "3.12.4-alpine", "3.12.9", "3.12.8-bookworm", "3.12.10-rc1-alpine", "latest"} {
		repo.TagObservations[tag] = registry.TagObservation{Digest: "sha256:" + strings.Repeat(string(rune('a'+i)), 64), FirstObservedAt: now.Add(-8 * 24 * time.Hour)}
	}
	rule := policy("")
	rule.Spec.Match.Tag = TagMatcher{Semver: "3"}
	out, err := Evaluate(rule, repo, now, nil)
	if err != nil || out["3.12.1-alpine"].Tag != "3.12.4-alpine" || out["3.12.8-bookworm"].Tag != "3.12.8-bookworm" || out["3.12.9"].Tag != "3.12.9" {
		t.Fatalf("flavored selections: %+v, %v", out, err)
	}
	if _, ok := out["latest"]; ok {
		t.Fatal("latest must not be a semver source")
	}
}

func TestSemverPolicyResolvesEachDeclaredVersionAndCalver(t *testing.T) {
	now := time.Now().UTC()
	repo := &registry.Repository{TagObservations: map[string]registry.TagObservation{}}
	for i, tag := range []string{"3.3.7", "3.3.22", "3.4.1", "3.4.2"} {
		repo.TagObservations[tag] = registry.TagObservation{Digest: "sha256:" + strings.Repeat(string(rune('a'+i)), 64), FirstObservedAt: now.Add(-8 * 24 * time.Hour)}
	}
	rule := policy("")
	rule.Spec.Match.Tag = TagMatcher{Semver: "3"}
	out, err := Evaluate(rule, repo, now, nil)
	if err != nil || out["3.3.7"].Tag != "3.3.22" || out["3.4.1"].Tag != "3.4.2" {
		t.Fatalf("semver selections: %+v, %v", out, err)
	}
	rule = policy("RELEASE.2025-01-01T00-00-00Z")
	rule.Spec.Selection.Calver = &Calver{Regex: `^RELEASE\.(?P<version>\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}Z)$`, Layout: "2006-01-02T15-04-05Z"}
	for _, tag := range []string{"RELEASE.2025-01-01T00-00-00Z", "RELEASE.2025-02-01T00-00-00Z"} {
		repo.TagObservations[tag] = registry.TagObservation{Digest: "sha256:" + strings.Repeat("a", 64), FirstObservedAt: now.Add(-8 * 24 * time.Hour)}
	}
	out, err = Evaluate(rule, repo, now, nil)
	if err != nil || out[rule.Spec.Match.Tag.Exact].Tag != "RELEASE.2025-02-01T00-00-00Z" {
		t.Fatalf("calver selections: %+v, %v", out, err)
	}
}

func TestCalverPolicyFromDashboardSyntax(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	regex := `^RELEASE\.(?<version>\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}Z)$`
	rule := policy("")
	rule.Spec.Match.Tag = TagMatcher{Regex: regex}
	rule.Spec.Selection.Calver = &Calver{Regex: regex, Layout: "2006-01-02T15-04-05Z"}
	repo := &registry.Repository{TagObservations: map[string]registry.TagObservation{}}
	for i, tag := range []string{"RELEASE.2026-09-16T00-00-00Z", "RELEASE.2026-10-26T00-00-00Z", "RELEASE.2026-11-12T00-00-00Z"} {
		days := []time.Duration{30, 20, 2}[i]
		repo.TagObservations[tag] = registry.TagObservation{Digest: "sha256:" + strings.Repeat(string(rune('a'+i)), 64), FirstObservedAt: now.Add(-days * 24 * time.Hour)}
	}
	out, err := Evaluate(rule, repo, now, nil)
	if err != nil || out["RELEASE.2026-09-16T00-00-00Z"].Tag != "RELEASE.2026-10-26T00-00-00Z" {
		t.Fatalf("calver selection with a one-week quarantine: %+v, %v", out, err)
	}
}

func TestReferenceParsingAndMatcherValidation(t *testing.T) {
	for _, tt := range []struct {
		ref, repository, tag string
		pinned               bool
	}{
		{"alpine:3", "docker.io/library/alpine", "3", false},
		{"index.docker.io/team/editor:v1.2.3", "docker.io/team/editor", "v1.2.3", false},
		{"registry.example:5000/team/editor:v1.2.3", "registry.example:5000/team/editor", "v1.2.3", false},
		{"registry.example/editor:v1.2.3@sha256:abc", "registry.example/editor", "v1.2.3", true},
	} {
		repo, tag, pinned := SplitReference(tt.ref)
		if repo != tt.repository || tag != tt.tag || pinned != tt.pinned {
			t.Fatalf("%s: %s %s %v", tt.ref, repo, tag, pinned)
		}
	}
	for _, matcher := range []TagMatcher{{}, {Exact: "3", Semver: "3"}, {Exact: "3", Regex: "^3$"}, {Regex: "3.*"}, {Semver: "v3"}, {Semver: "3.x"}, {Semver: "03"}, {Semver: "1.2.3.4"}} {
		if _, err := matcher.Matches("3.3.7"); err == nil {
			t.Fatalf("accepted invalid matcher %+v", matcher)
		}
	}
}

func TestSemverMatcherIsComponentWiseAndCombinesWithRegex(t *testing.T) {
	for _, tt := range []struct {
		matcher TagMatcher
		tags    map[string]bool
	}{
		{TagMatcher{Semver: "3"}, map[string]bool{"3": true, "3.1": true, "3.1.4": true, "v3.1.4": true, "30.1": false, "3.1.4.5": false, "3.1.4-rc1": false, "3.1-beta.2": false, "4.0.0": false,
			"3-alpine": true, "3.12.1-alpine": true, "3.12-bookworm": true, "3.12.1-alpine3.20": true, "3.12-slim-bookworm": true, "3.12-": false}},
		{TagMatcher{Semver: "3.1"}, map[string]bool{"3.1": true, "3.1.9": true, "3.10.0": false, "3": false}},
		{TagMatcher{Semver: "3.1.4"}, map[string]bool{"3.1.4": true, "v3.1.4": true, "3.1.40": false}},
		{TagMatcher{Semver: "*"}, map[string]bool{"1": true, "12.0.4": true, "v2.1": true, "latest": false, "1.0.0-rc1": false}},
		// Both set: a tag must satisfy the semver range AND the regex.
		{TagMatcher{Semver: "3", Regex: "^v.*$"}, map[string]bool{"v3.1.4": true, "3.1.4": false, "v4.0.0": false}},
	} {
		for tag, want := range tt.tags {
			if got, err := tt.matcher.Matches(tag); err != nil || got != want {
				t.Fatalf("%+v on %s: got %v, %v; want %v", tt.matcher, tag, got, err, want)
			}
		}
	}
}
