package imagepolicy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/codemowers/driftmower/internal/registry"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

type Controller struct {
	Dynamic dynamic.Interface

	mu        sync.Mutex
	running   map[string]bool
	runningAt time.Time
}

var containerImages = schema.GroupVersionResource{Group: Group, Version: "v1alpha1", Resource: "containerimages"}

// runningDigests are root manifest digests of images that nodestatd reports
// in use on any Node, keyed as repository@digest. Without nodestatd there is
// no running floor. One listing serves a scheduling round.
func (c *Controller) runningDigests(ctx context.Context) map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running != nil && time.Since(c.runningAt) < time.Minute {
		return c.running
	}
	running := map[string]bool{}
	list, err := c.Dynamic.Resource(containerImages).List(ctx, metav1.ListOptions{})
	if err == nil {
		for _, item := range list.Items {
			if unused, _, _ := unstructured.NestedBool(item.Object, "status", "unused"); unused {
				continue
			}
			digests, _, _ := unstructured.NestedStringSlice(item.Object, "repoDigests")
			for _, ref := range digests {
				repository, digest, ok := strings.Cut(ref, "@")
				if ok {
					canonical, _, _ := SplitReference(repository)
					running[canonical+"@"+digest] = true
				}
			}
		}
	}
	c.running, c.runningAt = running, time.Now()
	return running
}

func List(ctx context.Context, client dynamic.Interface, namespace string, policiesOnly bool) ([]Rule, error) {
	var rules []Rule
	for i, gvr := range Resources {
		if policiesOnly && i < 2 {
			continue
		}
		resource := client.Resource(gvr)
		var list *unstructured.UnstructuredList
		var err error
		if i%2 == 0 {
			list, err = resource.Namespace(namespace).List(ctx, metav1.ListOptions{})
		} else {
			list, err = resource.List(ctx, metav1.ListOptions{})
		}
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", gvr.Resource, err)
		}
		for _, object := range list.Items {
			r, err := Decode(object.Object)
			if err != nil {
				return nil, err
			}
			rules = append(rules, r)
		}
	}
	return rules, nil
}

// Repositories joins policy repositories to the normal catalog configuration.
// Only metadata is scraped; policy authors do not provide credentials or URLs.
// A status error is returned alongside the valid repositories, so one rule's
// write failure never stops scraping for the others.
func (c *Controller) Repositories(ctx context.Context) ([]registry.RepositoryConfig, error) {
	rules, err := List(ctx, c.Dynamic, "", true)
	if err != nil {
		return nil, err
	}
	var out []registry.RepositoryConfig
	var errs []error
	for _, r := range rules {
		if err := Validate(r); err != nil {
			if invalidReported(r, err) {
				continue
			}
			now := metav1.Now()
			status := Status{HighWatermarks: r.Status.HighWatermarks, ObservedGeneration: r.Generation, EvaluatedAt: now, Resolutions: map[string]Resolution{}, Conditions: []metav1.Condition{{Type: "Ready", Status: metav1.ConditionFalse, Reason: "InvalidPolicy", Message: err.Error(), ObservedGeneration: r.Generation, LastTransitionTime: now}}}
			errs = append(errs, c.writeStatus(ctx, r, status))
			continue
		}
		// Partial numeric tags such as 3 or 3.19 are declared sources, observed
		// so semver and regex matchers can find them; only full tags are selected.
		pattern := `^v?[0-9]+(?:\.[0-9]+){0,2}$`
		if r.Spec.Selection != nil && r.Spec.Selection.Calver != nil {
			pattern = r.Spec.Selection.Calver.Regex
		}
		out = append(out, registry.RepositoryConfig{Repository: r.Spec.Match.Repository, TagPattern: pattern})
	}
	return out, errors.Join(errs...)
}

// invalidReported avoids rewriting an unchanged InvalidPolicy status on every
// scheduling round.
func invalidReported(r Rule, err error) bool {
	if r.Status.ObservedGeneration != r.Generation {
		return false
	}
	for _, c := range r.Status.Conditions {
		if c.Type == "Ready" {
			return c.Status == metav1.ConditionFalse && c.Reason == "InvalidPolicy" && c.Message == err.Error()
		}
	}
	return false
}

// AfterScrape is called after the scraper persists a repository snapshot. It
// only records selections in policy status; it never changes workloads.
func (c *Controller) AfterScrape(ctx context.Context, repo *registry.Repository) error {
	// A scrape with errors (such as rate limiting) is not evidence that
	// releases disappeared: keep the persisted selections until a clean scrape.
	if len(repo.Errors) > 0 {
		return nil
	}
	rules, err := List(ctx, c.Dynamic, "", true)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range rules {
		if r.Spec.Match.Repository != repo.Repository || Validate(r) != nil {
			continue
		}
		now := time.Now().UTC()
		running := map[string]bool{}
		for key := range c.runningDigests(ctx) {
			if repository, digest, _ := strings.Cut(key, "@"); repository == repo.Repository {
				running[digest] = true
			}
		}
		resolutions, evaluateErr := Evaluate(r, repo, now, running)
		// Keys are declared source tags; the repository is immutable in the CRD.
		watermarks := map[string]string{}
		for source, tag := range r.Status.HighWatermarks {
			matches, err := r.Spec.Match.Tag.Matches(source)
			if err == nil && matches {
				watermarks[source] = tag
			}
		}
		if r.Status.ObservedGeneration == r.Generation {
			for source, resolution := range r.Status.Resolutions {
				if _, exists := watermarks[source]; !exists {
					watermarks[source] = resolution.Tag
				}
			}
		}
		for source, resolution := range resolutions {
			if _, exists := watermarks[source]; !exists && len(watermarks) >= 1000 {
				evaluateErr = fmt.Errorf("policy history exceeds 1000 source tags; narrow its matcher")
				resolutions = nil
				break
			}
			watermarks[source] = resolution.Tag
		}
		if resolutions == nil {
			resolutions = map[string]Resolution{}
		}
		status := Status{HighWatermarks: watermarks, ObservedGeneration: r.Generation, EvaluatedAt: metav1.NewTime(now), Resolutions: resolutions}
		condition := metav1.Condition{Type: "Ready", Status: metav1.ConditionTrue, Reason: "EligibleReleaseSelected", Message: "Selections use verified registry tags and first-observed digest age", ObservedGeneration: r.Generation, LastTransitionTime: metav1.NewTime(now)}
		if evaluateErr != nil {
			condition.Status = metav1.ConditionFalse
			condition.Reason = "EvaluationFailed"
			condition.Message = evaluateErr.Error()
		} else if len(resolutions) == 0 {
			condition.Status = metav1.ConditionFalse
			condition.Reason = "NoEligibleRelease"
			condition.Message = "No matching release has reached minReleaseAge"
		}
		for _, old := range r.Status.Conditions {
			if old.Type == condition.Type && old.Status == condition.Status {
				condition.LastTransitionTime = old.LastTransitionTime
			}
		}
		status.Conditions = []metav1.Condition{condition}
		errs = append(errs, c.writeStatus(ctx, r, status))
	}
	return errors.Join(errs...)
}

var digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// validStatus mirrors the CRD schema: status names tags and digests within the
// rule's own repository, never another image reference.
func validStatus(status Status) error {
	for source, tag := range status.HighWatermarks {
		if !tagPattern.MatchString(source) || !tagPattern.MatchString(tag) {
			return fmt.Errorf("high watermark %q=%q is not a plain tag", source, tag)
		}
	}
	for source, resolution := range status.Resolutions {
		if !tagPattern.MatchString(source) || !tagPattern.MatchString(resolution.Tag) || !digestPattern.MatchString(resolution.Digest) {
			return fmt.Errorf("resolution %q is not a plain tag and sha256 digest", source)
		}
	}
	return nil
}

func (c *Controller) writeStatus(ctx context.Context, r Rule, status Status) error {
	if err := validStatus(status); err != nil {
		return fmt.Errorf("refuse %s status: %w", r.Reference(), err)
	}
	gvr := Resources[2]
	if r.Namespace == "" {
		gvr = Resources[3]
	}
	// Replace the entire status: merge-patching a map would retain resolutions
	// that disappeared after a tag was removed or the matcher changed.
	patches := []map[string]any{}
	if r.ResourceVersion != "" {
		patches = append(patches, map[string]any{"op": "test", "path": "/metadata/resourceVersion", "value": r.ResourceVersion})
	}
	patches = append(patches, map[string]any{"op": "add", "path": "/status", "value": status})
	body, err := json.Marshal(patches)
	if err != nil {
		return err
	}
	var resource dynamic.ResourceInterface = c.Dynamic.Resource(gvr)
	if r.Namespace != "" {
		resource = c.Dynamic.Resource(gvr).Namespace(r.Namespace)
	}
	if _, err = resource.Patch(ctx, r.Name, types.JSONPatchType, body, metav1.PatchOptions{}, "status"); err != nil {
		return fmt.Errorf("update %s status: %w", r.Reference(), err)
	}
	return nil
}

func Validate(rule Rule) error {
	if !repoPattern.MatchString(rule.Spec.Match.Repository) {
		return fmt.Errorf("repository must be fully qualified")
	}
	if _, err := rule.Spec.Match.Tag.Matches(""); err != nil {
		return err
	}
	if o := rule.Spec.Match.Owner; o != nil && (o.APIVersion == "" || o.Kind == "" || o.Name == "") {
		return fmt.Errorf("owner requires apiVersion, kind and name")
	}
	if rule.IsOverride() {
		if rule.Spec.Selection != nil {
			return fmt.Errorf("overrides accept a fixed replacement, without selection")
		}
		if rule.Spec.Replacement == nil || !tagPattern.MatchString(rule.Spec.Replacement.Tag) {
			return fmt.Errorf("replacement requires a literal image tag")
		}
	} else if rule.Spec.Selection == nil {
		return fmt.Errorf("policy requires selection")
	}
	if s := rule.Spec.Selection; s != nil {
		if _, err := s.MinAge(); err != nil {
			return err
		}
		if s.Calver == nil {
			switch s.UpgradeLevel {
			case "", "patch", "minor", "major":
			default:
				return fmt.Errorf("invalid upgradeLevel")
			}
		} else {
			if s.UpgradeLevel != "" {
				return fmt.Errorf("calver and upgradeLevel are mutually exclusive")
			}
			re, err := regexp.Compile(s.Calver.Regex)
			if err != nil || len(s.Calver.Regex) < 2 || s.Calver.Regex[0] != '^' || s.Calver.Regex[len(s.Calver.Regex)-1] != '$' {
				return fmt.Errorf("calver regex must be valid and anchored")
			}
			if re.SubexpIndex("version") < 0 || s.Calver.Layout == "" {
				return fmt.Errorf("calver requires a named version capture and layout")
			}
		}
	}
	return nil
}
