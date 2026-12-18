package organization

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/client"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/events"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/machines"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/client_wrapper"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/config"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
)

const (
	OctoLintUnavailableTargets = "OctoLintUnavailableTargets"
	OctoLintUnavailableWorkers = "OctoLintUnavailableWorkers"
	unavailableHealthWindow    = 30 * 24 * time.Hour
	unavailableRecoveryLimit   = 100
	unavailableFlappingCount   = 5
	workerHealthEventPageSize  = 20
)

type OctopusUnavailableTargetsCheck struct {
	client       *client.Client
	config       *config.OctolintConfig
	errorHandler checks.OctopusClientErrorHandler
}

func NewOctopusUnavailableTargetsCheck(client *client.Client, cfg *config.OctolintConfig, errorHandler checks.OctopusClientErrorHandler) OctopusUnavailableTargetsCheck {
	return OctopusUnavailableTargetsCheck{client: client, config: cfg, errorHandler: errorHandler}
}

func (c OctopusUnavailableTargetsCheck) Id() string {
	return OctoLintUnavailableTargets
}

func (c OctopusUnavailableTargetsCheck) Execute(concurrency int) (checks.OctopusCheckResult, error) {
	if c.client == nil {
		return nil, errors.New("octoclient is nil")
	}
	if c.config == nil {
		return nil, errors.New("octolint config is nil")
	}
	zap.L().Debug("Starting check " + c.Id())
	defer func() { zap.L().Debug("Ended check " + c.Id()) }()

	targets, err := client_wrapper.GetMachines(0, c.client, c.client.GetSpaceID())
	if err != nil {
		return c.errorHandler.HandleError(c.Id(), checks.Organization, err)
	}
	candidates := make([]unavailableResource, 0)
	for _, target := range targets {
		if !target.IsDisabled && target.HealthStatus == "Unavailable" {
			candidates = append(candidates, unavailableResource{id: target.ID, name: target.Name})
		}
	}
	candidates = limitUnavailableResources(candidates, c.config.MaxUnavailableTargets)
	if len(candidates) == 0 {
		return checks.NewOctopusCheckResultImpl(
			"There are no unavailable deployment targets",
			c.Id(),
			"",
			checks.Ok,
			checks.Organization), nil
	}

	assessments, err := assessUnavailableResources(c.client, candidates, concurrency)
	if err != nil {
		return c.errorHandler.HandleError(c.Id(), checks.Organization, err)
	}
	return unavailableResult(c.Id(),
		"The following targets are unavailable and have not recovered in the last 30 days:",
		"Flapping targets (5 or more recoveries in the last 30 days):",
		assessments,
		checks.Organization), nil
}

type OctopusUnavailableWorkersCheck struct {
	client       *client.Client
	config       *config.OctolintConfig
	errorHandler checks.OctopusClientErrorHandler
}

func NewOctopusUnavailableWorkersCheck(client *client.Client, cfg *config.OctolintConfig, errorHandler checks.OctopusClientErrorHandler) OctopusUnavailableWorkersCheck {
	return OctopusUnavailableWorkersCheck{client: client, config: cfg, errorHandler: errorHandler}
}

func (c OctopusUnavailableWorkersCheck) Id() string {
	return OctoLintUnavailableWorkers
}

func (c OctopusUnavailableWorkersCheck) Execute(concurrency int) (checks.OctopusCheckResult, error) {
	if c.client == nil {
		return nil, errors.New("octoclient is nil")
	}
	if c.config == nil {
		return nil, errors.New("octolint config is nil")
	}
	zap.L().Debug("Starting check " + c.Id())
	defer func() { zap.L().Debug("Ended check " + c.Id()) }()

	workers, err := client_wrapper.GetWorkers(0, c.client, c.client.GetSpaceID())
	if err != nil {
		return c.errorHandler.HandleError(c.Id(), checks.Organization, err)
	}
	unavailableWorkers := make([]*machines.Worker, 0)
	for _, worker := range workers {
		if !worker.IsDisabled && worker.HealthStatus == "Unavailable" {
			unavailableWorkers = append(unavailableWorkers, worker)
		}
	}
	sort.Slice(unavailableWorkers, func(i, j int) bool {
		return strings.ToLower(unavailableWorkers[i].Name) < strings.ToLower(unavailableWorkers[j].Name)
	})
	if c.config.MaxUnavailableWorkers > 0 && len(unavailableWorkers) > c.config.MaxUnavailableWorkers {
		unavailableWorkers = unavailableWorkers[:c.config.MaxUnavailableWorkers]
	}
	if len(unavailableWorkers) == 0 {
		return checks.NewOctopusCheckResultImpl(
			"There are no unavailable workers",
			c.Id(),
			"",
			checks.Ok,
			checks.Organization), nil
	}

	workerPools, err := c.client.WorkerPools.GetAll()
	if err != nil {
		return c.errorHandler.HandleError(c.Id(), checks.Organization, err)
	}
	poolNames := make(map[string]string, len(workerPools))
	for _, pool := range workerPools {
		poolNames[pool.ID] = pool.Name
	}

	candidates := make([]unavailableResource, 0, len(unavailableWorkers))
	for _, worker := range unavailableWorkers {
		candidates = append(candidates, unavailableResource{id: worker.ID, name: worker.Name})
	}
	assessments, err := assessUnavailableResources(c.client, candidates, concurrency)
	if err != nil {
		return c.errorHandler.HandleError(c.Id(), checks.Organization, err)
	}

	hasUnrecoveredWorker := false
	for _, assessment := range assessments {
		if assessment.recoveries == 0 {
			hasUnrecoveredWorker = true
			break
		}
	}
	if hasUnrecoveredWorker {
		hasWorkerHealthEvents, err := hasAnyWorkerHealthEvents(c.client)
		if err != nil {
			return c.errorHandler.HandleError(c.Id(), checks.Organization, err)
		}
		if !hasWorkerHealthEvents {
			return checks.NewOctopusCheckResultImpl(
				"Worker health events not found; cannot confirm unavailable-worker recovery history",
				c.Id(),
				"",
				checks.Error,
				checks.Organization), nil
		}
	}

	usableWorkersByPool := make(map[string]bool)
	for _, worker := range workers {
		if worker.IsDisabled || (worker.HealthStatus != "Healthy" && worker.HealthStatus != "HasWarnings") {
			continue
		}
		for _, poolID := range worker.WorkerPoolIDs {
			usableWorkersByPool[poolID] = true
		}
	}
	for index := range assessments {
		worker := findWorkerByID(unavailableWorkers, assessments[index].id)
		if worker == nil {
			continue
		}
		poolNamesForWorker := make([]string, 0, len(worker.WorkerPoolIDs))
		lastInPool := false
		for _, poolID := range worker.WorkerPoolIDs {
			name := poolNames[poolID]
			if name == "" {
				name = poolID
			}
			poolNamesForWorker = append(poolNamesForWorker, name)
			if !usableWorkersByPool[poolID] {
				lastInPool = true
			}
		}
		if len(poolNamesForWorker) > 0 {
			assessments[index].poolNames = poolNamesForWorker
		}
		assessments[index].lastWorkerInPool = lastInPool
	}

	return unavailableResult(c.Id(),
		"The following workers are unavailable and have not recovered in the last 30 days:",
		"Flapping workers (5 or more recoveries in the last 30 days):",
		assessments,
		checks.Organization), nil
}

type unavailableResource struct {
	id   string
	name string
}

type unavailableAssessment struct {
	id               string
	name             string
	recoveries       int
	poolNames        []string
	lastWorkerInPool bool
}

func limitUnavailableResources(resources []unavailableResource, limit int) []unavailableResource {
	sort.Slice(resources, func(i, j int) bool {
		return strings.ToLower(resources[i].name) < strings.ToLower(resources[j].name)
	})
	if limit > 0 && len(resources) > limit {
		return resources[:limit]
	}
	return resources
}

func assessUnavailableResources(octopusClient *client.Client, resources []unavailableResource, concurrency int) ([]unavailableAssessment, error) {
	assessments := make([]unavailableAssessment, len(resources))
	from := time.Now().UTC().Add(-unavailableHealthWindow).Format(time.RFC3339)
	if concurrency < 1 {
		concurrency = 1
	}
	group, _ := errgroup.WithContext(context.Background())
	group.SetLimit(concurrency)
	for index, resource := range resources {
		index, resource := index, resource
		group.Go(func() error {
			result, err := octopusClient.Events.Get(events.EventsQuery{
				Regarding:       resource.id,
				EventCategories: []string{"MachineHealthy"},
				From:            from,
				Spaces:          []string{octopusClient.GetSpaceID()},
				Take:            unavailableRecoveryLimit,
			})
			if err != nil {
				return err
			}
			recoveries := len(result.Items)
			if recoveries == unavailableRecoveryLimit {
				recoveries++
			}
			assessments[index] = unavailableAssessment{id: resource.id, name: resource.name, recoveries: recoveries}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return assessments, nil
}

func unavailableResult(id, findingsHeader, flappingHeader string, assessments []unavailableAssessment, category string) checks.OctopusCheckResult {
	findings := make([]string, 0)
	flapping := make([]string, 0)
	for _, assessment := range assessments {
		switch {
		case assessment.recoveries == 0:
			findings = append(findings, formatUnavailableAssessment(assessment))
		case assessment.recoveries >= unavailableFlappingCount:
			recoveryCount := fmt.Sprintf("%d", assessment.recoveries)
			if assessment.recoveries > unavailableRecoveryLimit {
				recoveryCount = fmt.Sprintf("%d+", unavailableRecoveryLimit)
			}
			flapping = append(flapping, fmt.Sprintf("%s (flapping: %s recoveries)", formatUnavailableAssessment(assessment), recoveryCount))
		}
	}
	if len(findings) == 0 && len(flapping) == 0 {
		return checks.NewOctopusCheckResultImpl(
			"No unavailable resources have remained unrecovered for 30 days",
			id,
			"",
			checks.Ok,
			category)
	}

	lines := make([]string, 0, len(findings)+len(flapping)+2)
	if len(findings) > 0 {
		lines = append(lines, findingsHeader)
		lines = append(lines, findings...)
	}
	if len(flapping) > 0 {
		lines = append(lines, flappingHeader)
		lines = append(lines, flapping...)
	}
	severity := checks.Ok
	if len(findings) > 0 {
		severity = checks.Warning
	}
	return checks.NewOctopusCheckResultImpl(strings.Join(lines, "\n"), id, "", severity, category)
}

func formatUnavailableAssessment(assessment unavailableAssessment) string {
	line := assessment.name
	if len(assessment.poolNames) > 0 {
		line += " (pool: " + strings.Join(assessment.poolNames, ", ") + ")"
	}
	if assessment.lastWorkerInPool {
		line += " (last worker in pool)"
	}
	return line
}

func hasAnyWorkerHealthEvents(octopusClient *client.Client) (bool, error) {
	for skip := 0; ; {
		result, err := octopusClient.Events.Get(events.EventsQuery{
			EventCategories: []string{"MachineHealthy"},
			Spaces:          []string{octopusClient.GetSpaceID()},
			Skip:            skip,
			Take:            workerHealthEventPageSize,
		})
		if err != nil {
			return false, err
		}
		for _, event := range result.Items {
			for _, relatedID := range event.RelatedDocumentIds {
				if strings.HasPrefix(relatedID, "Workers-") {
					return true, nil
				}
			}
		}
		if len(result.Items) < workerHealthEventPageSize {
			return false, nil
		}
		skip += len(result.Items)
	}
}

func findWorkerByID(workers []*machines.Worker, id string) *machines.Worker {
	for _, worker := range workers {
		if worker.ID == id {
			return worker
		}
	}
	return nil
}
