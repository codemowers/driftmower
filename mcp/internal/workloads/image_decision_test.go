package workloads

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/codemowers/driftmower/internal/imagepolicy"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestProjectedImageDecisionRetainsDeclaredReferenceForLaterUpgrades(t *testing.T) {
	running := "registry.example/editor:3.3.22@sha256:" + strings.Repeat("a", 64)
	decision := imagepolicy.Decision{Field: "containers", Container: "editor", Original: "registry.example/editor:3", Resolved: running, Rule: "ImageUpgradePolicy/team/editor"}
	for _, tt := range []struct {
		name  string
		alter func(*imagepolicy.Decision)
		want  bool
	}{
		{"valid", func(*imagepolicy.Decision) {}, true},
		{"another repository", func(d *imagepolicy.Decision) { d.Original = "registry.example/other:3" }, false},
		{"another resolved image", func(d *imagepolicy.Decision) { d.Resolved = "registry.example/editor:other" }, false},
		{"arbitrary annotation", func(d *imagepolicy.Decision) { d.Rule = "unrelated/secret value" }, false},
		{"malformed tag", func(d *imagepolicy.Decision) { d.Original = "registry.example/editor:3\nprivate text" }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := decision
			tt.alter(&d)
			body, err := json.Marshal([]imagepolicy.Decision{d})
			if err != nil {
				t.Fatal(err)
			}
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{UID: "editor-pod", Name: "editor", Namespace: "team", Annotations: map[string]string{imagepolicy.Annotation: string(body)}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "editor", Image: running}}}}
			result := project(t, "Pod", pod).Pod.Containers[0]
			if (result.OriginalImage != "") != tt.want {
				t.Fatalf("unexpected decision retention: %+v", result)
			}
			if tt.want && (result.OriginalImage != decision.Original || result.ImageRule != decision.Rule) {
				t.Fatalf("decision lost: %+v", result)
			}
		})
	}
}
