package organization

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/config"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/octoclient"
)

func TestUnavailableResultReportsUnrecoveredAndFlappingResources(t *testing.T) {
	result := unavailableResult(
		OctoLintUnavailableWorkers,
		"The following workers are unavailable and have not recovered in the last 30 days:",
		"Flapping workers (5 or more recoveries in the last 30 days):",
		[]unavailableAssessment{
			{id: "Workers-1", name: "No Recovery", recoveries: 0, poolNames: []string{"Build"}, lastWorkerInPool: true},
			{id: "Workers-2", name: "Recovered", recoveries: 2},
			{id: "Workers-3", name: "Flapping", recoveries: 5, poolNames: []string{"Deploy"}},
		},
		checks.Organization)

	if result.Severity() != checks.Warning {
		t.Fatalf("expected warning severity, got %v", result.Severity())
	}
	want := "The following workers are unavailable and have not recovered in the last 30 days:\n" +
		"No Recovery (pool: Build) (last worker in pool)\n" +
		"Flapping workers (5 or more recoveries in the last 30 days):\n" +
		"Flapping (pool: Deploy) (flapping: 5 recoveries)"
	if result.Description() != want {
		t.Fatalf("unexpected result message:\n%s\nwant:\n%s", result.Description(), want)
	}
}

func TestUnavailableResultReportsFlappingAsAnOkSideNote(t *testing.T) {
	result := unavailableResult(
		OctoLintUnavailableTargets,
		"The following targets are unavailable and have not recovered in the last 30 days:",
		"Flapping targets (5 or more recoveries in the last 30 days):",
		[]unavailableAssessment{{name: "Flapping", recoveries: 5}},
		checks.Organization)

	if result.Severity() != checks.Ok {
		t.Fatalf("expected flapping side note to retain OK severity, got %v", result.Severity())
	}
}

func TestLimitUnavailableResourcesSortsAndCapsAfterFiltering(t *testing.T) {
	candidates := []unavailableResource{
		{id: "Machines-2", name: "Zebra"},
		{id: "Machines-1", name: "Alpha"},
		{id: "Machines-3", name: "Middle"},
	}

	limited := limitUnavailableResources(candidates, 2)
	if len(limited) != 2 || limited[0].name != "Alpha" || limited[1].name != "Middle" {
		t.Fatalf("unexpected limited resources: %+v", limited)
	}
}

func TestHasAnyWorkerHealthEventsPagesUntilWorkerEventFound(t *testing.T) {
	requestedSkips := make([]string, 0)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api", "/api/", "/api/Spaces-1":
			writeTestOctopusRoot(writer)
		case "/api/events":
			if request.URL.Query().Get("eventCategories") != "MachineHealthy" {
				t.Errorf("expected MachineHealthy event filter, got %q", request.URL.Query().Get("eventCategories"))
			}
			requestedSkips = append(requestedSkips, request.URL.Query().Get("skip"))
			items := make([]map[string]any, 0)
			if len(requestedSkips) == 1 {
				for i := 0; i < workerHealthEventPageSize; i++ {
					items = append(items, map[string]any{"RelatedDocumentIds": []string{fmt.Sprintf("Machines-%d", i)}})
				}
			} else {
				items = append(items, map[string]any{"RelatedDocumentIds": []string{"Workers-1"}})
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": items,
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

	hasEvents, err := hasAnyWorkerHealthEvents(apiClient)
	if err != nil {
		t.Fatal(err)
	}
	if !hasEvents {
		t.Fatal("expected worker health event to be found on the second page")
	}
	if len(requestedSkips) != 2 || requestedSkips[0] != "" || requestedSkips[1] != "20" {
		t.Fatalf("expected event pagination skips [0 20], got %v", requestedSkips)
	}
}

func TestHasAnyWorkerHealthEventsReturnsFalseWhenNoWorkerEventsExist(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api", "/api/", "/api/Spaces-1":
			writeTestOctopusRoot(writer)
		case "/api/events":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{{"RelatedDocumentIds": []string{"Machines-1"}}},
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

	hasEvents, err := hasAnyWorkerHealthEvents(apiClient)
	if err != nil {
		t.Fatal(err)
	}
	if hasEvents {
		t.Fatal("expected no worker health events")
	}
}

func TestUnavailableTargetsCheckFlagsTargetsWithoutRecentRecovery(t *testing.T) {
	var recoveryQueries int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api", "/api/", "/api/Spaces-1":
			writeTestOctopusRoot(writer)
		case "/api/Spaces-1/machines":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{
					testMachine("Machines-1", "Unavailable", false),
					testMachine("Machines-2", "Unavailable", true),
					testMachine("Machines-3", "Healthy", false),
				},
			})
		case "/api/events":
			recoveryQueries++
			if request.URL.Query().Get("regarding") != "Machines-1" {
				t.Errorf("expected event query for enabled unavailable target, got %q", request.URL.Query().Get("regarding"))
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"Items": []any{}})
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	apiClient, err := octoclient.CreateClient(server.URL, "Spaces-1", "API-TEST")
	if err != nil {
		t.Fatal(err)
	}
	check := NewOctopusUnavailableTargetsCheck(
		apiClient,
		&config.OctolintConfig{MaxUnavailableTargets: 100},
		checks.OctopusClientPermissiveErrorHandler{})

	result, err := check.Execute(2)
	if err != nil {
		t.Fatal(err)
	}
	if result.Severity() != checks.Warning || !strings.Contains(result.Description(), "target-1") {
		t.Fatalf("expected unavailable target warning, got severity %d: %s", result.Severity(), result.Description())
	}
	if recoveryQueries != 1 {
		t.Fatalf("expected one recovery query for enabled unavailable target, got %d", recoveryQueries)
	}
}

func TestUnavailableWorkersCheckIncludesPoolAndLastWorkerContext(t *testing.T) {
	tests := []struct {
		name                string
		workerHealthEventID string
		wantSeverity        int
		wantDescription     string
	}{
		{
			name:                "worker health events exist",
			workerHealthEventID: "Workers-2",
			wantSeverity:        checks.Warning,
			wantDescription:     "Worker 1 (pool: Build) (last worker in pool)",
		},
		{
			name:            "worker health events absent",
			wantSeverity:    checks.Error,
			wantDescription: "Worker health events not found",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				switch request.URL.Path {
				case "/api", "/api/", "/api/Spaces-1":
					writeTestOctopusRoot(writer)
				case "/api/Spaces-1/workers":
					_ = json.NewEncoder(writer).Encode(map[string]any{
						"Items": []map[string]any{
							testWorker("Workers-1", "Unavailable", false, []string{"WorkerPools-1"}),
						},
					})
				case "/api/Spaces-1/workerpools", "/api/Spaces-1/workerpools/all":
					_ = json.NewEncoder(writer).Encode([]map[string]any{
						{"Id": "WorkerPools-1", "Name": "Build"},
					})
				case "/api/events":
					if request.URL.Query().Get("regarding") == "Workers-1" {
						_ = json.NewEncoder(writer).Encode(map[string]any{"Items": []any{}})
						return
					}
					items := []map[string]any{}
					if test.workerHealthEventID != "" {
						items = append(items, map[string]any{"RelatedDocumentIds": []string{test.workerHealthEventID}})
					}
					_ = json.NewEncoder(writer).Encode(map[string]any{"Items": items})
				default:
					http.NotFound(writer, request)
				}
			}))
			defer server.Close()

			apiClient, err := octoclient.CreateClient(server.URL, "Spaces-1", "API-TEST")
			if err != nil {
				t.Fatal(err)
			}
			check := NewOctopusUnavailableWorkersCheck(
				apiClient,
				&config.OctolintConfig{MaxUnavailableWorkers: 100},
				checks.OctopusClientPermissiveErrorHandler{})

			result, err := check.Execute(2)
			if err != nil {
				t.Fatal(err)
			}
			if result.Severity() != test.wantSeverity {
				t.Fatalf("expected severity %d, got %d: %s", test.wantSeverity, result.Severity(), result.Description())
			}
			if !strings.Contains(result.Description(), test.wantDescription) {
				t.Fatalf("expected description to contain %q, got:\n%s", test.wantDescription, result.Description())
			}
		})
	}
}

func writeTestOctopusRoot(writer http.ResponseWriter) {
	writer.Header().Set("Content-Type", "application/json")
	_, _ = writer.Write([]byte(`{
		"Application": "Octopus Deploy",
		"Version": "2026.1.0",
		"ApiVersion": "3.0.0",
		"InstallationId": "79af4d4a-dc7f-479c-b0c5-8bf30cb0a827",
		"Links": {
			"Self": "/api",
			"Events": "/api/events{/id}{?skip,regarding,regardingAny,eventCategories,from,take,spaces}",
			"WorkerPools": "/api/Spaces-1/workerpools{/id}{?skip,take,ids,partialName}"
		}
	}`))
}

func testMachine(id, healthStatus string, disabled bool) map[string]any {
	return map[string]any{
		"Id":           id,
		"Name":         "target-" + strings.TrimPrefix(id, "Machines-"),
		"HealthStatus": healthStatus,
		"IsDisabled":   disabled,
		"Endpoint":     map[string]any{"CommunicationStyle": "None"},
	}
}

func testWorker(id, healthStatus string, disabled bool, workerPoolIDs []string) map[string]any {
	return map[string]any{
		"Id":            id,
		"Name":          "Worker " + strings.TrimPrefix(id, "Workers-"),
		"HealthStatus":  healthStatus,
		"IsDisabled":    disabled,
		"WorkerPoolIds": workerPoolIDs,
		"Endpoint":      map[string]any{"CommunicationStyle": "None"},
	}
}
