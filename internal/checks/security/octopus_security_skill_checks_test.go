package security

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/config"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/octoclient"
)

func TestFullAccessAgentKeysCheckFiltersAndRedactsKeyValues(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if writeSecurityTestRoot(writer, request.URL.Path) {
			return
		}
		switch request.URL.Path {
		case "/api/users":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{
					{"Id": "users-agent", "Username": "build-agent"},
					{"Id": "users-human", "Username": "operator"},
				},
			})
		case "/api/users/users-agent/apikeys":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Id":          "apikeys-agent",
						"ApiKey":      map[string]string{"Hint": "API-ABCD"},
						"ActorType":   "AiAgent",
						"AccessLevel": "FullAccess",
						"Purpose":     "release automation",
					},
					{
						"Id":          "apikeys-limited",
						"ActorType":   "AiAgent",
						"AccessLevel": "Scoped",
					},
				},
			})
		case "/api/users/users-human/apikeys":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{{
					"Id":          "apikeys-human",
					"ActorType":   "Human",
					"AccessLevel": "FullAccess",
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

	check := NewOctopusFullAccessAgentKeysCheck(octopusClient, &config.OctolintConfig{}, checks.OctopusClientPermissiveErrorHandler{})
	result, err := check.Execute(1)
	if err != nil {
		t.Fatal(err)
	}
	if result.Severity() != checks.Warning {
		t.Fatalf("expected warning, got %v", result.Severity())
	}
	if want := "API-ABCD... (build-agent, purpose: release automation, never expires)"; !strings.Contains(result.Description(), want) {
		t.Fatalf("expected finding %q in %q", want, result.Description())
	}
	if strings.Contains(result.Description(), "apikeys-limited") || strings.Contains(result.Description(), "apikeys-human") {
		t.Fatalf("reported a non-agent full-access key: %s", result.Description())
	}
}

func TestFailedLoginsGroupsUserAttemptsAndFlagsFullKeyInAuditLog(t *testing.T) {
	fullKey := "API-ABCDEFGHIJKLMNOPQRSTUVWX"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if writeSecurityTestRoot(writer, request.URL.Path) {
			return
		}
		switch request.URL.Path {
		case "/api/users":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{{"Id": "users-alice", "Username": "Alice", "EmailAddress": "alice@example.test"}},
			})
		case "/api/users/users-alice/apikeys":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{{
					"Id":      "apikeys-alice",
					"ApiKey":  map[string]string{"Hint": "API-ABCD"},
					"Purpose": "automation",
				}},
			})
		case "/api/events":
			if request.URL.Query().Get("eventCategories") != "LoginFailed,LoginBanned,IpAddressBanned" {
				t.Errorf("unexpected event categories: %q", request.URL.Query().Get("eventCategories"))
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Category": "LoginFailed",
						"Message":  "Login failed for alice from 192.0.2.1",
						"Occurred": "2026-12-17T12:00:00Z",
					},
					{
						"Category": "LoginFailed",
						"Message":  "Login failed for ALICE from 192.0.2.1",
						"Occurred": "2026-12-17T13:00:00Z",
					},
					{
						"Category": "LoginFailed",
						"Message":  "Login failed for " + fullKey + " from 192.0.2.2",
						"Occurred": "2026-12-17T14:00:00Z",
					},
				},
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

	check := NewOctopusFailedLoginsCheck(octopusClient, &config.OctolintConfig{FailedLoginDays: 30}, checks.OctopusClientPermissiveErrorHandler{})
	result, err := check.Execute(1)
	if err != nil {
		t.Fatal(err)
	}
	if result.Severity() != checks.Warning {
		t.Fatalf("expected warning, got %v", result.Severity())
	}
	description := result.Description()
	if !strings.Contains(description, "alice from 192.0.2.1: 2 attempts") ||
		!strings.Contains(description, "API-ABCD...") ||
		!strings.Contains(description, "audit log message holds the full key: revoke it") {
		t.Fatalf("missing grouped login/key findings: %s", description)
	}
	if strings.Contains(description, fullKey) {
		t.Fatalf("full API key leaked into result: %s", description)
	}
}

func writeSecurityTestRoot(writer http.ResponseWriter, path string) bool {
	if path != "/api" && path != "/api/" && path != "/api/Spaces-1" {
		return false
	}
	writer.Header().Set("Content-Type", "application/json")
	_, _ = writer.Write([]byte(`{
		"Application": "Octopus Deploy",
		"Version": "2026.1.0",
		"ApiVersion": "3.0.0",
		"Links": {"Self": "/api"}
	}`))
	return true
}
