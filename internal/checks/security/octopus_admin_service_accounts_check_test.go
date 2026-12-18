package security

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/permissions"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/config"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/octoclient"
)

func TestAdminServiceAccountChecksReportHighestLevelAndReuseAnalysis(t *testing.T) {
	var userListRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if writeSecurityTestRoot(writer, request.URL.Path) {
			return
		}
		switch request.URL.Path {
		case "/api/users":
			userListRequests.Add(1)
			if request.URL.Query().Get("isServiceAccount") != "true" {
				t.Errorf("expected service account filter, got %v", request.URL.Query())
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{{
					"Id":                 "users-agent",
					"Username":           "build-agent",
					"IsActive":           false,
					"IsService":          true,
					"IsServiceAccount":   true,
					"ServiceAccountType": "Agent",
				}},
			})
		case "/api/spaces":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{{"Id": "Spaces-1", "Name": "Default"}},
			})
		case "/api/users/users-agent/permissions":
			if request.URL.Query().Get("includeSystem") != "true" || request.URL.Query().Get("spaces") != "Spaces-1" {
				t.Errorf("expected complete permission query, got %v", request.URL.Query())
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"SystemPermissions": []string{"AdministerSystem", "TeamEdit"},
				"Teams":             []map[string]any{{"Id": "teams-admin", "Name": "Octopus Administrators"}},
				"SpacePermissions": map[string]any{
					"TeamEdit": []map[string]any{{"SpaceId": "Spaces-1"}},
				},
			})
		case "/api/teams/teams-admin/scopeduserroles":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{{"UserRoleId": "userroles-admin", "TeamId": "teams-admin"}},
			})
		case "/api/userroles":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{{
					"Id":                       "userroles-admin",
					"GrantedSystemPermissions": []string{"AdministerSystem"},
					"GrantedSpacePermissions":  []string{"TeamEdit"},
				}},
			})
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	octopusClient, err := octoclient.CreateClient(server.URL, "Spaces-1", "API-TEST")
	if err != nil {
		t.Fatal(err)
	}

	serviceAccountsCheck, agentAccountsCheck := NewOctopusAdminServiceAccountChecks(
		octopusClient,
		&config.OctolintConfig{},
		checks.OctopusClientPermissiveErrorHandler{},
	)
	serviceResult, err := serviceAccountsCheck.Execute(1)
	if err != nil {
		t.Fatal(err)
	}
	agentResult, err := agentAccountsCheck.Execute(1)
	if err != nil {
		t.Fatal(err)
	}

	if serviceResult.Severity() != checks.Warning || !strings.Contains(serviceResult.Description(), "build-agent (AI agent) (inactive) - System administrator (teams: Octopus Administrators)") {
		t.Fatalf("unexpected service-account result: %s", serviceResult.Description())
	}
	if agentResult.Severity() != checks.Warning || !strings.Contains(agentResult.Description(), "build-agent (inactive) - System administrator (teams: Octopus Administrators)") {
		t.Fatalf("unexpected AI-agent result: %s", agentResult.Description())
	}
	if userListRequests.Load() != 1 {
		t.Fatalf("expected shared admin analysis to list service accounts once, got %d calls", userListRequests.Load())
	}
}

func TestEffectiveAdminAccessUsesHighestLevel(t *testing.T) {
	set := &permissions.UserPermissionSet{
		SystemPermissions: []string{"ConfigureServer"},
		SpacePermissions: permissions.SpacePermissions{
			TeamEdit: []permissions.UserPermissionRestriction{{SpaceID: "Spaces-1"}},
		},
	}
	level, spaces := effectiveAdminAccess(set)
	if level != adminSystemManager || len(spaces) != 0 {
		t.Fatalf("expected system manager to take precedence, got level %v spaces %v", level, spaces)
	}

	set.SystemPermissions = []string{"AdministerSystem"}
	level, spaces = effectiveAdminAccess(set)
	if level != adminSystemAdministrator || len(spaces) != 0 {
		t.Fatalf("expected system administrator to take precedence, got level %v spaces %v", level, spaces)
	}
}
