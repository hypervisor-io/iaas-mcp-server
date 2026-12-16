package tools_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/hypervisor-io/iaas-mcp-server/internal/tools"
)

func TestDockerGitSourceRefusalsReachToolsWithoutReplay(t *testing.T) {
	for _, refusal := range []struct {
		status int
		reason string
	}{
		{409, "git_deployment_in_progress"}, {403, "insufficient_scope"}, {409, "git_source_retry_unsupported"},
	} {
		for _, action := range []string{"delete", "retry", "check_status", "control"} {
			t.Run(action+"/"+refusal.reason, func(t *testing.T) {
				calls := 0
				cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls++
					path := "/instance/inst-1/docker/dep-1"
					method := "POST"
					switch action {
					case "delete":
						method = "DELETE"
					case "check_status":
						path += "/check-status"
					case "control":
						path += "/restart"
					default:
						path += "/retry"
					}
					if r.Method != method || r.URL.Path != path {
						t.Errorf("request=%s %s", r.Method, r.URL.Path)
					}
					w.Header().Set("Retry-After", "1")
					writeJSON(w, refusal.status, map[string]any{"success": false, "reason": refusal.reason, "message": "Control refused."})
				}))
				input := map[string]any{"instance_id": "inst-1", "deployment_id": "dep-1"}
				if action == "delete" {
					input["confirm"] = true
				}
				if action == "control" {
					input["action"] = "restart"
				}
				res := callTool(t, cs, "user.docker_deployment."+action, input)
				if !res.IsError || !strings.Contains(resultText(t, res), refusal.reason) || calls != 1 {
					t.Fatalf("calls=%d result=%s", calls, resultText(t, res))
				}
			})
		}
	}
}

func TestDockerGitReadWorksWithoutBuildLog(t *testing.T) {
	cs := connectSession(t, dockerMock())
	res := callTool(t, cs, "user.docker_deployment.get", map[string]any{"instance_id": "inst-1", "deployment_id": "dep-1"})
	var dep tools.DockerDeploymentResult
	unmarshalResult(t, res, &dep)
	if dep.Deployment["status"] != "running" {
		t.Fatalf("deployment=%+v", dep)
	}
	if _, ok := dep.Deployment["build_log"]; ok {
		t.Fatal("tool fabricated a build log")
	}
}
