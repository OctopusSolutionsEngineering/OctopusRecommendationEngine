package organization

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/core"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/deployments"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/config"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/octoclient"
)

func TestProcessTemplateCandidatesCheckLoadsBulkProcesses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api", "/api/", "/api/Spaces-1":
			writeTestOctopusRoot(writer)
		case "/api/Spaces-1/projects":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{
					testProject("Projects-1", "Application A", "DeploymentProcesses-1", false),
					testProject("Projects-2", "Application B", "DeploymentProcesses-2", false),
					testProject("Projects-3", "Disabled", "DeploymentProcesses-3", true),
				},
			})
		case "/api/Spaces-1/deploymentprocesses":
			ids := request.URL.Query().Get("ids")
			if strings.Contains(ids, "DeploymentProcesses-3") {
				t.Errorf("disabled project's process should not be requested: %q", ids)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{
					testDeploymentProcess("DeploymentProcesses-1", "Projects-1"),
					testDeploymentProcess("DeploymentProcesses-2", "Projects-2"),
				},
			})
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	apiClient, err := octoclient.CreateClient(server.URL, "Spaces-1", "API-TEST")
	if err != nil {
		t.Fatal(err)
	}
	check := NewOctopusProcessTemplateCandidatesCheck(
		apiClient,
		&config.OctolintConfig{ProcessSimilarityThreshold: 0.8, MinTemplateSteps: 3},
		checks.OctopusClientPermissiveErrorHandler{})

	result, err := check.Execute(2)
	if err != nil {
		t.Fatal(err)
	}
	if result.Severity() != checks.Warning {
		t.Fatalf("expected warning severity, got %v: %s", result.Severity(), result.Description())
	}
	if !strings.Contains(result.Description(), "Application A, Application B (2 projects, 4 steps, 100% similar") {
		t.Fatalf("expected the matching projects in the result, got:\n%s", result.Description())
	}
}

func TestDeploymentProcessTokensIgnoreDisabledActionsAndIdentifyTemplates(t *testing.T) {
	process := &deployments.DeploymentProcess{
		Steps: []*deployments.DeploymentStep{
			{Actions: []*deployments.DeploymentAction{
				{ActionType: "Octopus.Script", IsDisabled: true},
				{
					ActionType: "Octopus.Script",
					Properties: map[string]core.PropertyValue{
						processTemplateActionTemplateID: core.NewPropertyValue("ActionTemplates-1", false),
					},
				},
				{
					ActionType: "Octopus.ProcessTemplate",
					Properties: map[string]core.PropertyValue{
						processTemplateReferenceSlug: core.NewPropertyValue("standard-deploy", false),
					},
				},
			}},
		},
	}

	tokens := deploymentProcessTokens(process, map[string]string{"ActionTemplates-1": "Notify"})
	if len(tokens) != 2 {
		t.Fatalf("expected 2 enabled action tokens, got %d", len(tokens))
	}
	if tokens[0] != (processToken{kind: "template", value: "ActionTemplates-1", label: "Notify"}) {
		t.Fatalf("unexpected step-template token: %+v", tokens[0])
	}
	if tokens[1] != (processToken{kind: "process", value: "standard-deploy", label: "Process template: standard-deploy"}) {
		t.Fatalf("unexpected process-template token: %+v", tokens[1])
	}
}

func testProject(id, name, deploymentProcessID string, disabled bool) map[string]any {
	return map[string]any{
		"Id":                  id,
		"Name":                name,
		"DeploymentProcessId": deploymentProcessID,
		"IsDisabled":          disabled,
		"LifecycleId":         "Lifecycles-1",
		"ProjectGroupId":      "ProjectGroups-1",
	}
}

func testDeploymentProcess(id, projectID string) map[string]any {
	actionTypes := []string{"Octopus.Script", "Octopus.TentaclePackage", "Octopus.IIS", "Octopus.HealthCheck"}
	steps := make([]map[string]any, 0, len(actionTypes))
	for index, actionType := range actionTypes {
		steps = append(steps, map[string]any{
			"Actions": []map[string]any{{
				"ActionType": actionType,
				"Name":       "Step " + string(rune('A'+index)),
			}},
		})
	}
	return map[string]any{
		"Id":        id,
		"ProjectId": projectID,
		"Steps":     steps,
	}
}

func TestFindProcessCandidateGroupsUsesCompleteLinkage(t *testing.T) {
	a := []processToken{{kind: "type", value: "a"}, {kind: "type", value: "b"}, {kind: "type", value: "c"}, {kind: "type", value: "d"}}
	b := []processToken{{kind: "type", value: "a"}, {kind: "type", value: "b"}, {kind: "type", value: "c"}, {kind: "type", value: "d"}, {kind: "type", value: "e"}}
	c := []processToken{{kind: "type", value: "b"}, {kind: "type", value: "c"}, {kind: "type", value: "d"}, {kind: "type", value: "e"}}

	compared, groups, skipped := findProcessCandidateGroups([]processCandidate{
		{name: "A", tokens: a},
		{name: "B", tokens: b},
		{name: "C", tokens: c},
		{name: "Too short", tokens: a[:2]},
	}, 0.8, 3)

	if compared != 3 || skipped != 1 {
		t.Fatalf("unexpected project counts: compared=%d skipped=%d", compared, skipped)
	}
	if len(groups) != 1 {
		t.Fatalf("expected one complete-linkage group, got %d", len(groups))
	}
	if len(groups[0].projects) != 2 || groups[0].projects[0] != "A" || groups[0].projects[1] != "B" {
		t.Fatalf("unexpected project group: %v", groups[0].projects)
	}
}

func TestFindProcessCandidateGroupsRequiresDifferentStepKinds(t *testing.T) {
	repeatedScript := []processToken{
		{kind: "type", value: "script"},
		{kind: "type", value: "script"},
		{kind: "type", value: "script"},
	}

	_, groups, _ := findProcessCandidateGroups([]processCandidate{
		{name: "A", tokens: repeatedScript},
		{name: "B", tokens: repeatedScript},
	}, 0.8, 3)

	if len(groups) != 0 {
		t.Fatalf("expected no candidate group for one repeated step kind, got %v", groups)
	}
}
