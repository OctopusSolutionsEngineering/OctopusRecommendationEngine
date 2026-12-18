package args

import (
	"testing"

	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/defaults"
)

func TestUnavailableAndProcessCandidateOptions(t *testing.T) {
	cfg, err := ParseArgs([]string{
		"-url=https://octopus.example",
		"-apiKey=API-TEST",
		"-space=Spaces-1",
		"-configPath=" + t.TempDir(),
		"-maxUnavailableTargets=7",
		"-maxUnavailableWorkers=4",
		"-processSimilarityThreshold=0.9",
		"-minTemplateSteps=5",
		"-failedLoginDays=14",
	})
	if err != nil {
		t.Fatal(err)
	}

	if cfg.MaxUnavailableTargets != 7 || cfg.MaxUnavailableWorkers != 4 {
		t.Fatalf("unexpected unavailable scan limits: targets=%d workers=%d", cfg.MaxUnavailableTargets, cfg.MaxUnavailableWorkers)
	}
	if cfg.ProcessSimilarityThreshold != 0.9 || cfg.MinTemplateSteps != 5 {
		t.Fatalf("unexpected process candidate options: threshold=%v minSteps=%d", cfg.ProcessSimilarityThreshold, cfg.MinTemplateSteps)
	}
	if cfg.FailedLoginDays != 14 {
		t.Fatalf("unexpected failed login window: %d", cfg.FailedLoginDays)
	}
}

func TestOrganizationCheckOptionDefaults(t *testing.T) {
	cfg, err := ParseArgs([]string{
		"-url=https://octopus.example",
		"-apiKey=API-TEST",
		"-space=Spaces-1",
		"-configPath=" + t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	if cfg.MaxUnavailableTargets != defaults.MaxUnavailableTargets || cfg.MaxUnavailableWorkers != defaults.MaxUnavailableWorkers {
		t.Fatalf("unexpected unavailable scan defaults: targets=%d workers=%d", cfg.MaxUnavailableTargets, cfg.MaxUnavailableWorkers)
	}
	if cfg.ProcessSimilarityThreshold != defaults.ProcessSimilarityThreshold || cfg.MinTemplateSteps != defaults.MinTemplateSteps {
		t.Fatalf("unexpected process candidate defaults: threshold=%v minSteps=%d", cfg.ProcessSimilarityThreshold, cfg.MinTemplateSteps)
	}
	if cfg.FailedLoginDays != defaults.FailedLoginDays {
		t.Fatalf("unexpected failed login default: %d", cfg.FailedLoginDays)
	}
}
