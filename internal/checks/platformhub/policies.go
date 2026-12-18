package platformhub

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
)

type policyCountCheck struct {
	service *Service
}

func (c policyCountCheck) Id() string {
	return OctoLintPlatformHubPolicyCount
}

func (c policyCountCheck) Execute(concurrency int) (checks.OctopusCheckResult, error) {
	defer logStart(c.Id())()
	if c.service.client == nil {
		return nil, errors.New("octoclient is nil")
	}

	policies, err := c.service.getPolicies()
	if err != nil {
		return failureResult(c.Id(), "Failed to get the Platform Hub policy collection: "+err.Error()), nil
	}
	if len(policies) < 2 {
		return checks.NewOctopusCheckResultImpl(
			fmt.Sprintf("The instance has fewer than 2 Platform Hub policies defined (found %d):", len(policies)),
			c.Id(),
			"",
			checks.Warning,
			checks.Organization), nil
	}
	return checks.NewOctopusCheckResultImpl(
		fmt.Sprintf("The instance has %d Platform Hub policies defined", len(policies)),
		c.Id(),
		"",
		checks.Ok,
		checks.Organization), nil
}

type policiesEnabledCheck struct {
	service *Service
}

func (c policiesEnabledCheck) Id() string {
	return OctoLintPlatformHubPoliciesEnabled
}

func (c policiesEnabledCheck) Execute(concurrency int) (checks.OctopusCheckResult, error) {
	defer logStart(c.Id())()
	if c.service.client == nil {
		return nil, errors.New("octoclient is nil")
	}

	policies, err := c.service.getPolicies()
	if err != nil {
		return failureResult(c.Id(), "Failed to get the Platform Hub policy collection: "+err.Error()), nil
	}

	findings := make([]string, 0)
	hasErrors := false
	for _, item := range policies {
		versions, err := c.service.getPolicyVersions(item.Slug)
		if err != nil {
			hasErrors = true
			findings = append(findings, fmt.Sprintf("%s (error reading versions: %v)", item.Name, err))
			continue
		}

		active := false
		for _, version := range versions {
			if version.IsActive {
				active = true
				break
			}
		}
		if active {
			continue
		}
		if len(versions) == 0 {
			findings = append(findings, item.Name+" (never published)")
		} else {
			findings = append(findings, fmt.Sprintf("%s (no active version; latest %s)", item.Name, versions[0].Version))
		}
	}

	if len(findings) == 0 {
		return checks.NewOctopusCheckResultImpl(
			"All Platform Hub policies have an active published version",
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
		"The following Platform Hub policies are not active:\n"+strings.Join(findings, "\n"),
		c.Id(),
		"",
		severity,
		checks.Organization), nil
}
