package factory

import (
	"testing"

	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks/organization"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks/security"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/config"
)

func TestProcessTemplateCandidatesCheckIsOptIn(t *testing.T) {
	factory := NewOctopusCheckFactory(nil, "", "")

	defaultChecks, err := factory.BuildAllChecks(&config.OctolintConfig{})
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range defaultChecks {
		if check.Id() == organization.OctoLintProcessTemplateCandidates {
			t.Fatal("process-template candidates should not run by default")
		}
	}

	selectedChecks, err := factory.BuildAllChecks(&config.OctolintConfig{
		OnlyTests: organization.OctoLintProcessTemplateCandidates,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(selectedChecks) != 1 || selectedChecks[0].Id() != organization.OctoLintProcessTemplateCandidates {
		t.Fatalf("expected only the selected process-template candidates check, got %v", checkIDs(selectedChecks))
	}
}

func TestSkillSecurityChecksAreRegistered(t *testing.T) {
	expectedIDs := []string{
		security.OctoLintFullAccessAgentKeys,
		security.OctoLintFailedLogins,
		security.OctoLintAdminServiceAccounts,
		security.OctoLintAdminAgentServiceAccounts,
	}
	factory := NewOctopusCheckFactory(nil, "", "")
	selected, err := factory.BuildAllChecks(&config.OctolintConfig{OnlyTests: "OctoLintFullAccessAgentKeys,OctoLintFailedLogins,OctoLintAdminServiceAccounts,OctoLintAdminAgentServiceAccounts"})
	if err != nil {
		t.Fatal(err)
	}
	got := checkIDs(selected)
	if len(got) != len(expectedIDs) {
		t.Fatalf("expected checks %v, got %v", expectedIDs, got)
	}
	for i := range expectedIDs {
		if got[i] != expectedIDs[i] {
			t.Fatalf("expected checks %v, got %v", expectedIDs, got)
		}
	}
}

func checkIDs(checks []checks.OctopusCheck) []string {
	ids := make([]string, 0, len(checks))
	for _, check := range checks {
		ids = append(ids, check.Id())
	}
	return ids
}
