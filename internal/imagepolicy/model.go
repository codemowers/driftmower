// Package imagepolicy implements explicit image overrides and scraper-evaluated
// upgrade policies. Admission consumes persisted decisions, never registry APIs.
package imagepolicy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const Group = "codemowers.io"

// Annotation records Driftmower admission decisions on rewritten Pods.
const Annotation = "driftmower.codemowers.io/image-decisions"

var Resources = []schema.GroupVersionResource{
	{Group: Group, Version: "v1alpha1", Resource: "imageoverrides"},
	{Group: Group, Version: "v1alpha1", Resource: "clusterimageoverrides"},
	{Group: Group, Version: "v1alpha1", Resource: "imageupgradepolicies"},
	{Group: Group, Version: "v1alpha1", Resource: "clusterimageupgradepolicies"},
}

// Decision describes a recorded image rewrite on an existing Pod.
type Decision struct {
	Container string `json:"container"`
	Field     string `json:"field"`
	Original  string `json:"original"`
	Resolved  string `json:"resolved"`
	Rule      string `json:"rule"`
}

// TagMatcher is an exact tag, or a semver prefix and/or an anchored regex; when
// both are set, a tag must satisfy both.
type TagMatcher struct {
	Exact  string `json:"exact,omitempty"`
	Semver string `json:"semver,omitempty"`
	Regex  string `json:"regex,omitempty"`
}

var semverValue = regexp.MustCompile(`^(\*|(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){0,2})$`)

// SemverPattern expands a semver matcher to an anchored regex: "3" matches 3,
// 3.1 and 3.1.4, "3.1" matches 3.1 and 3.1.x, and "*" any numeric version.
// Tags may be spelled with a v prefix and a flavor suffix such as -alpine;
// Matches additionally rejects prerelease suffixes such as -rc1.
func SemverPattern(value string) (string, error) {
	if !semverValue.MatchString(value) {
		return "", fmt.Errorf("semver must be *, MAJOR, MAJOR.MINOR or MAJOR.MINOR.PATCH without a v prefix")
	}
	number := `(?:0|[1-9][0-9]*)`
	if value == "*" {
		return `^v?` + number + `(?:\.` + number + `){0,2}(?:` + flavorSuffix + `)?$`, nil
	}
	parts := strings.Split(value, ".")
	return `^v?` + strings.Join(parts, `\.`) + `(?:\.` + number + `){0,` + fmt.Sprint(3-len(parts)) + `}(?:` + flavorSuffix + `)?$`, nil
}

func (m TagMatcher) Matches(tag string) (bool, error) {
	if (m.Exact != "") == (m.Semver != "" || m.Regex != "") {
		return false, fmt.Errorf("specify exact, or semver and/or regex")
	}
	if m.Exact != "" {
		return tag == m.Exact, nil
	}
	var patterns []string
	if m.Semver != "" {
		pattern, err := SemverPattern(m.Semver)
		if err != nil {
			return false, err
		}
		if IsPrerelease(tag) {
			return false, nil
		}
		patterns = append(patterns, pattern)
	}
	if m.Regex != "" {
		if !strings.HasPrefix(m.Regex, "^") || !strings.HasSuffix(m.Regex, "$") {
			return false, fmt.Errorf("tag regex must be anchored")
		}
		patterns = append(patterns, m.Regex)
	}
	for _, pattern := range patterns {
		ok, err := regexp.MatchString(pattern, tag)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

type Owner struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
}
type Match struct {
	Repository string     `json:"repository"`
	Tag        TagMatcher `json:"tag"`
	Owner      *Owner     `json:"owner,omitempty"`
}
type Calver struct {
	Regex  string `json:"regex"`
	Layout string `json:"layout"`
}
type Selection struct {
	UpgradeLevel  string  `json:"upgradeLevel,omitempty"`
	MinReleaseAge string  `json:"minReleaseAge,omitempty"`
	Calver        *Calver `json:"calver,omitempty"`
}
type Spec struct {
	Match       Match `json:"match"`
	Replacement *struct {
		Tag string `json:"tag"`
	} `json:"replacement,omitempty"`
	Selection *Selection `json:"selection,omitempty"`
	Reason    string     `json:"reason,omitempty"`
}
type Resolution struct {
	Tag             string      `json:"tag"`
	Digest          string      `json:"digest"`
	FirstObservedAt metav1.Time `json:"firstObservedAt"`
	EligibleAt      metav1.Time `json:"eligibleAt"`
	AgeBasis        string      `json:"ageBasis"`
}
type Status struct {
	HighWatermarks     map[string]string     `json:"highWatermarks,omitempty"`
	ObservedGeneration int64                 `json:"observedGeneration"`
	EvaluatedAt        metav1.Time           `json:"evaluatedAt"`
	Resolutions        map[string]Resolution `json:"resolutions"`
	Conditions         []metav1.Condition    `json:"conditions"`
}
type Rule struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              Spec   `json:"spec"`
	Status            Status `json:"status,omitempty"`
}

func Decode(object map[string]any) (Rule, error) {
	b, err := json.Marshal(object)
	if err != nil {
		return Rule{}, err
	}
	var r Rule
	err = json.Unmarshal(b, &r)
	return r, err
}
func (r Rule) IsOverride() bool  { return strings.HasSuffix(r.Kind, "ImageOverride") }
func (r Rule) Reference() string { return r.Kind + "/" + r.Namespace + "/" + r.Name }
func (r Rule) Ready() bool {
	if r.Status.ObservedGeneration != r.Generation {
		return false
	}
	for _, c := range r.Status.Conditions {
		if c.Type == "Ready" {
			return c.Status == metav1.ConditionTrue
		}
	}
	return false
}
func (s Selection) MinAge() (time.Duration, error) {
	if s.MinReleaseAge == "" {
		return 7 * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s.MinReleaseAge)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("invalid minReleaseAge %q", s.MinReleaseAge)
	}
	return d, nil
}

var repoPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*(:[0-9]+)?/[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`)
var tagPattern = regexp.MustCompile(`^[\w][\w.-]{0,127}$`)

// SplitReference also canonicalizes Docker Hub aliases, without interpreting
// registry ports as tag separators. Digest-pinned declarations are immutable.
func SplitReference(ref string) (repository, tag string, pinned bool) {
	if strings.Contains(ref, "@") {
		ref, _, _ = strings.Cut(ref, "@")
		pinned = true
	}
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		tag, ref = ref[i+1:], ref[:i]
	}
	if tag == "" {
		tag = "latest"
	}
	first, _, slash := strings.Cut(ref, "/")
	if !slash || (!strings.ContainsAny(first, ".:") && first != "localhost") {
		ref = "docker.io/" + ref
	}
	ref = strings.Replace(ref, "index.docker.io/", "docker.io/", 1)
	if strings.HasPrefix(ref, "docker.io/") && strings.Count(ref, "/") == 1 {
		ref = "docker.io/library/" + strings.TrimPrefix(ref, "docker.io/")
	}
	return ref, tag, pinned
}
