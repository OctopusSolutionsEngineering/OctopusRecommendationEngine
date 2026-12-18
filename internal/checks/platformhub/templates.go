package platformhub

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
)

type processTemplateCountCheck struct {
	service *Service
}

func (c processTemplateCountCheck) Id() string {
	return OctoLintPlatformHubProcessTemplateCount
}

func (c processTemplateCountCheck) Execute(concurrency int) (checks.OctopusCheckResult, error) {
	defer logStart(c.Id())()
	if c.service.client == nil {
		return nil, errors.New("octoclient is nil")
	}

	templates, err := c.service.getProcessTemplates()
	if err != nil {
		return failureResult(c.Id(), "Failed to get the Platform Hub process-template collection: "+err.Error()), nil
	}
	if len(templates) == 0 {
		return checks.NewOctopusCheckResultImpl(
			"No Platform Hub process templates are defined.",
			c.Id(),
			"",
			checks.Warning,
			checks.Organization), nil
	}
	return checks.NewOctopusCheckResultImpl(
		fmt.Sprintf("The instance has %d Platform Hub process templates defined", len(templates)),
		c.Id(),
		"",
		checks.Ok,
		checks.Organization), nil
}

type processTemplatesPublishedCheck struct {
	service *Service
}

func (c processTemplatesPublishedCheck) Id() string {
	return OctoLintPlatformHubProcessTemplatesPublished
}

func (c processTemplatesPublishedCheck) Execute(concurrency int) (checks.OctopusCheckResult, error) {
	defer logStart(c.Id())()
	if c.service.client == nil {
		return nil, errors.New("octoclient is nil")
	}

	templates, err := c.service.getProcessTemplates()
	if err != nil {
		return failureResult(c.Id(), "Failed to get the Platform Hub process-template collection: "+err.Error()), nil
	}

	findings := make([]string, 0)
	hasErrors := false
	for _, template := range templates {
		versions, err := c.service.getTemplateVersionSummary(template.Slug, "")
		if err != nil {
			hasErrors = true
			findings = append(findings, fmt.Sprintf("%s (error reading versions: %v)", template.Name, err))
			continue
		}
		switch {
		case !versions.HasVersions:
			findings = append(findings, template.Name+" (never published)")
		case versions.LatestStable == "":
			findings = append(findings, template.Name+" (pre-release only)")
		}
	}

	if len(findings) == 0 {
		return checks.NewOctopusCheckResultImpl(
			"All Platform Hub process templates have a published stable version",
			c.Id(),
			"",
			checks.Ok,
			checks.Organization), nil
	}

	sort.Strings(findings)
	severity := checks.Warning
	if hasErrors {
		severity = checks.Error
	}
	return checks.NewOctopusCheckResultImpl(
		"The following Platform Hub process templates are not published:\n"+strings.Join(findings, "\n"),
		c.Id(),
		"",
		severity,
		checks.Organization), nil
}
