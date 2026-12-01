package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/codemowers/driftmower/internal/imagepolicy"
	"github.com/codemowers/driftmower/mcp/internal/auth"
	"github.com/codemowers/driftmower/mcp/internal/workloads"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type verifyImageUpgradeInput struct {
	Namespace  string `json:"namespace" jsonschema:"Namespace of a caller-visible Pod that runs the repository"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
}

// addImageVerifyTool lets the registry scraper look up only repositories that
// a caller-visible Pod already runs, so the tool cannot reach arbitrary hosts
// with the scraper's network position or registry credentials.
func addImageVerifyTool(s *mcp.Server, w *Workloads, m auth.Mapping) {
	if w.Registry == nil || w.Cache == nil {
		return
	}
	mcp.AddTool(s, &mcp.Tool{Name: "verify_image_upgrade", InputSchema: inputSchema[verifyImageUpgradeInput](nil), Title: "Verify image upgrade tag", Description: "Verify that an exact registry tag exists for a proposed image override of a repository that a caller-visible Pod in the namespace runs. Does not mutate workloads or select policy versions. Git release tags may differ from registry tags.", Annotations: readOnly("Verify image upgrade")}, func(ctx context.Context, req *mcp.CallToolRequest, in verifyImageUpgradeInput) (*mcp.CallToolResult, map[string]string, error) {
		id, err := callerIdentity(req, m)
		if err != nil {
			return nil, nil, err
		}
		if in.Namespace == "" {
			return nil, nil, errors.New("namespace is required")
		}
		pods, _, err := w.Cache.Pods(ctx, in.Namespace, id)
		if err != nil {
			return nil, nil, err
		}
		if !runsRepository(pods, in.Repository) {
			return nil, nil, fmt.Errorf("no visible Pod in namespace %s runs %s", in.Namespace, in.Repository)
		}
		var out map[string]string
		err = w.Registry.JSON(ctx, http.MethodPost, "/v1/verify-tag", map[string]string{"repository": in.Repository, "tag": in.Tag}, &out)
		return nil, out, err
	})
}

func runsRepository(pods []workloads.PodSnapshot, repository string) bool {
	for _, pod := range pods {
		for _, c := range pod.Containers {
			for _, image := range []string{c.Image, c.OriginalImage} {
				if image == "" {
					continue
				}
				if repo, _, _ := imagepolicy.SplitReference(image); repo == repository {
					return true
				}
			}
		}
	}
	return false
}
