package platformhub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/octoclient"
)

func writeTestOctopusRoot(writer http.ResponseWriter, path string) bool {
	if path != "/api" && path != "/api/" && path != "/api/Spaces-1" {
		return false
	}

	writer.Header().Set("Content-Type", "application/json")
	_, _ = writer.Write([]byte(`{
		"Application": "Octopus Deploy",
		"Version": "2023.1.9626",
		"ApiVersion": "3.0.0",
		"InstallationId": "79af4d4a-dc7f-479c-b0c5-8bf30cb0a827",
		"Links": {"Self": "/api"}
	}`))
	return true
}

func TestGetPoliciesPagesUsingTotalItemsCount(t *testing.T) {
	requestedSkips := make([]string, 0)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if writeTestOctopusRoot(writer, request.URL.Path) {
			return
		}
		switch request.URL.Path {
		case "/api/platformhub/versioncontrol":
			_, _ = writer.Write([]byte(`{"DefaultBranch":"main"}`))
		case "/api/platformhub/main/policies":
			skip := request.URL.Query().Get("skip")
			requestedSkips = append(requestedSkips, skip)
			if skip == "0" {
				_, _ = writer.Write([]byte(`{"Policies":[{"Name":"First","Slug":"first"}],"TotalItemsCount":2}`))
				return
			}
			_, _ = writer.Write([]byte(`{"Policies":[{"Name":"Second","Slug":"second"}],"TotalItemsCount":2}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	service := newTestService(t, server)
	policies, err := service.getPolicies()
	if err != nil {
		t.Fatal(err)
	}
	if len(policies) != 2 {
		t.Fatalf("expected 2 policies, got %d", len(policies))
	}
	if len(requestedSkips) != 2 || requestedSkips[0] != "0" || requestedSkips[1] != "1" {
		t.Fatalf("expected pagination skips [0 1], got %v", requestedSkips)
	}
}

func TestGetTemplateVersionSummaryFindsLatestStableAfterPrerelease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if writeTestOctopusRoot(writer, request.URL.Path) {
			return
		}
		if request.URL.Path != "/api/platformhub/processtemplates/demo/versions" {
			http.NotFound(writer, request)
			return
		}
		if request.URL.Query().Get("versionMask") != "1.X" {
			t.Errorf("expected versionMask=1.X, got %q", request.URL.Query().Get("versionMask"))
		}
		var response []processTemplateVersion
		switch request.URL.Query().Get("skip") {
		case "0":
			response = []processTemplateVersion{{Version: "2.0.0-beta", IsPreRelease: true}}
		case "1":
			response = []processTemplateVersion{{Version: "1.4.0"}}
		default:
			t.Errorf("unexpected skip value %q", request.URL.Query().Get("skip"))
		}
		if err := json.NewEncoder(writer).Encode(response); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	service := newTestService(t, server)
	summary, err := service.getTemplateVersionSummary("demo", "1.X")
	if err != nil {
		t.Fatal(err)
	}
	if !summary.HasVersions || summary.LatestSeen != "2.0.0-beta" || summary.LatestStable != "1.4.0" {
		t.Fatalf("unexpected version summary: %+v", summary)
	}
}

func TestIsBehindLatestHonorsFloatingMajorMasks(t *testing.T) {
	tests := []struct {
		name       string
		pinned     string
		latest     string
		mask       string
		wantBehind bool
		wantErr    bool
	}{
		{name: "floating same major", pinned: "1.4.0", latest: "1.9.0", mask: "1.X", wantBehind: false},
		{name: "floating newer major", pinned: "1.9.0", latest: "2.0.0", mask: "1.X", wantBehind: true},
		{name: "exact older version", pinned: "2.0.1", latest: "2.0.4", mask: "2.0.1", wantBehind: true},
		{name: "exact latest version", pinned: "2.0.4", latest: "2.0.4", mask: "2.0.4", wantBehind: false},
		{name: "invalid version", pinned: "bad", latest: "2.0.4", mask: "bad", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := isBehindLatest(test.pinned, test.latest, test.mask)
			if (err != nil) != test.wantErr {
				t.Fatalf("isBehindLatest() error = %v, wantErr %v", err, test.wantErr)
			}
			if got != test.wantBehind {
				t.Fatalf("isBehindLatest() = %v, want %v", got, test.wantBehind)
			}
		})
	}
}

func TestFormatUnusedTemplateShowsAuditScope(t *testing.T) {
	tests := []struct {
		name    string
		share   spaceShare
		scanned bool
		want    string
	}{
		{
			name: "unshared",
			want: "demo (not shared to any space)",
		},
		{
			name:    "only audited space",
			share:   spaceShare{IndividuallySharedSpaceIDs: []string{"Spaces-1"}},
			scanned: true,
			want:    "demo (shared to Default; no references)",
		},
		{
			name:    "shared to all spaces",
			share:   spaceShare{SharedToAllSpaces: true},
			scanned: true,
			want:    "demo (shared to all spaces; no references in audited space Default)",
		},
	}
	names := map[string]string{"Spaces-1": "Default"}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := formatUnusedTemplate("demo", test.share, names, "Spaces-1", test.scanned)
			if got != test.want {
				t.Fatalf("formatUnusedTemplate() = %q, want %q", got, test.want)
			}
		})
	}
}

func newTestService(t *testing.T, server *httptest.Server) *Service {
	t.Helper()
	apiClient, err := octoclient.CreateClient(server.URL, "Spaces-1", "API-TEST")
	if err != nil {
		t.Fatal(err)
	}
	return &Service{client: apiClient}
}
