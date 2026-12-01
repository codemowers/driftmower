package imagepolicy

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/codemowers/driftmower/internal/registry"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	k8stesting "k8s.io/client-go/testing"
)

func ruleObject(t *testing.T, rule Rule) *unstructured.Unstructured {
	t.Helper()
	rule.APIVersion = Group + "/v1alpha1"
	body, err := json.Marshal(rule)
	if err != nil {
		t.Fatal(err)
	}
	var object unstructured.Unstructured
	if err = json.Unmarshal(body, &object.Object); err != nil {
		t.Fatal(err)
	}
	return &object
}

func stored(t *testing.T, client interface {
	Resource(schema.GroupVersionResource) dynamic.NamespaceableResourceInterface
}, name string) Rule {
	t.Helper()
	object, err := client.Resource(Resources[2]).Namespace("team").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rule, err := Decode(object.Object)
	if err != nil {
		t.Fatal(err)
	}
	return rule
}

func TestScrapeEvaluationPersistsSelectionWithoutChangingWorkloads(t *testing.T) {
	rule := policy("3")
	client := fakeClient(ruleObject(t, rule))
	controller := Controller{Dynamic: client}
	repo := &registry.Repository{Repository: "registry.example/editor", TagObservations: map[string]registry.TagObservation{"3.3.22": {Digest: "sha256:" + strings.Repeat("a", 64), FirstObservedAt: time.Now().Add(-8 * 24 * time.Hour)}}}
	for range 2 {
		if err := controller.AfterScrape(context.Background(), repo); err != nil {
			t.Fatal(err)
		}
	}
	got := stored(t, client, rule.Name)
	if !got.Ready() || got.Status.Resolutions["3"].Tag != "3.3.22" || got.Status.HighWatermarks["3"] != "3.3.22" {
		t.Fatalf("policy status: %+v", got.Status)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() == "patch" && action.GetSubresource() != "status" {
			t.Fatalf("evaluation changed %s", action.GetResource().Resource)
		}
	}
	// A scrape with errors, such as rate limiting, keeps persisted selections.
	failed := &registry.Repository{Repository: repo.Repository, Errors: []string{"429"}}
	if err := controller.AfterScrape(context.Background(), failed); err != nil {
		t.Fatal(err)
	}
	if got := stored(t, client, rule.Name); !got.Ready() || got.Status.Resolutions["3"].Tag != "3.3.22" {
		t.Fatalf("failed scrape erased selections: %+v", got.Status)
	}
	// Removing evidence must remove the old map entry atomically.
	repo.TagObservations = map[string]registry.TagObservation{}
	if err := controller.AfterScrape(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	got = stored(t, client, rule.Name)
	if got.Ready() || len(got.Status.Resolutions) != 0 {
		t.Fatalf("removed resolution retained: %+v", got.Status)
	}
	// Repeated scrapes of only older evidence must not erase the monotonic
	// floor, including after an intervening empty/failed evaluation.
	repo.TagObservations = map[string]registry.TagObservation{"3.3.7": {Digest: "sha256:" + strings.Repeat("b", 64), FirstObservedAt: time.Now().Add(-8 * 24 * time.Hour)}}
	for range 2 {
		if err := controller.AfterScrape(context.Background(), repo); err != nil {
			t.Fatal(err)
		}
	}
	got = stored(t, client, rule.Name)
	if got.Ready() || len(got.Status.Resolutions) != 0 || got.Status.HighWatermarks["3"] != "3.3.22" {
		t.Fatalf("selection downgraded after losing evidence: %+v", got.Status)
	}
}

func TestPolicyRepositoriesValidateCalverWithoutStoppingOtherScrapes(t *testing.T) {
	valid := policy("3")
	invalid := policy("RELEASE.2025")
	invalid.Name = "invalid"
	invalid.Spec.Selection.Calver = &Calver{Regex: "[", Layout: "2006"}
	invalid.Status.HighWatermarks = map[string]string{"3": "3.3.22"}
	client := fakeClient(ruleObject(t, valid), ruleObject(t, invalid))
	controller := Controller{Dynamic: client}
	repositories, err := controller.Repositories(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(repositories) != 1 || repositories[0].Repository != valid.Spec.Match.Repository || !regexp.MustCompile(repositories[0].TagPattern).MatchString("3") {
		t.Fatalf("repositories must include partial declared tags: %+v", repositories)
	}
	stored, err := client.Resource(Resources[2]).Namespace("team").Get(context.Background(), invalid.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(stored.Object)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Ready() || decoded.Status.HighWatermarks["3"] != "3.3.22" {
		t.Fatal("invalid policy erased its highest selected version")
	}
	for _, action := range client.Actions() {
		if patch, ok := action.(k8stesting.PatchAction); ok && patch.GetName() == "invalid" {
			return
		}
	}
	t.Fatal("invalid policy was not reported in status")
}

func TestInvalidPolicyStatusIsWrittenOnce(t *testing.T) {
	invalid := policy("3")
	invalid.Spec.Selection.Calver = &Calver{Regex: "[", Layout: "2006"}
	client := fakeClient(ruleObject(t, invalid))
	controller := Controller{Dynamic: client}
	for range 3 {
		if _, err := controller.Repositories(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	patches := 0
	for _, action := range client.Actions() {
		if action.GetVerb() == "patch" {
			patches++
		}
	}
	if patches != 1 {
		t.Fatalf("unchanged InvalidPolicy status written %d times", patches)
	}
}

func TestStatusHoldsOnlyTagsAndDigests(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	for _, status := range []Status{
		{HighWatermarks: map[string]string{"registry.example/editor:3": "3.3.22"}},
		{HighWatermarks: map[string]string{"3": "evil.example/editor:3.3.22"}},
		{Resolutions: map[string]Resolution{"3": {Tag: "3.3.22@" + digest, Digest: digest}}},
		{Resolutions: map[string]Resolution{"3": {Tag: "3.3.22", Digest: "latest"}}},
	} {
		if validStatus(status) == nil {
			t.Fatalf("status accepted an image reference: %+v", status)
		}
	}
	if err := validStatus(Status{HighWatermarks: map[string]string{"3": "3.3.22"}, Resolutions: map[string]Resolution{"3": {Tag: "3.3.22", Digest: digest}}}); err != nil {
		t.Fatal(err)
	}
}
