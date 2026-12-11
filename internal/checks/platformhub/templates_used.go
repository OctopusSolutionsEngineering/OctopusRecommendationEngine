package platformhub

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/client"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/core"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/deployments"
	projectresources "github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/projects"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/client_wrapper"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/config"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/excluder"
)

type templateReference struct {
	project     string
	versionMask string
}

type processTemplatesUsedCheck struct {
	service *Service
}

func (c processTemplatesUsedCheck) Id() string {
	return OctoLintPlatformHubProcessTemplatesUsed
}

func (c processTemplatesUsedCheck) Execute(concurrency int) (checks.OctopusCheckResult, error) {
	defer logStart(c.Id())()
	if c.service.client == nil {
		return nil, errors.New("octoclient is nil")
	}

	templates, err := c.service.getProcessTemplates()
	if err != nil {
		return failureResult(c.Id(), "Failed to get the Platform Hub process-template collection: "+err.Error()), nil
	}

	published := make(map[string]processTemplate)
	summaries := make(map[string]versionSummary)
	errorsFound := make([]string, 0)
	unusedFindings := make([]string, 0)
	shares := make(map[string]spaceShare)
	spaceNames := make(map[string]string)

	spaces, spaceErr := c.service.getSpaces()
	if spaceErr != nil {
		errorsFound = append(errorsFound, "Failed to resolve space names: "+spaceErr.Error())
	} else {
		for _, space := range spaces {
			spaceNames[space.ID] = space.Name
		}
	}

	currentSpaceID := c.service.client.GetSpaceID()
	for _, template := range templates {
		summary, err := c.service.getTemplateVersionSummary(template.Slug, "")
		if err != nil {
			errorsFound = append(errorsFound, fmt.Sprintf("%s (error reading versions: %v)", template.Name, err))
			continue
		}
		if summary.LatestStable == "" {
			continue
		}
		published[template.Slug] = template
		summaries[template.Slug] = summary

		share, err := c.service.getShare(template.Slug)
		if err != nil {
			errorsFound = append(errorsFound, fmt.Sprintf("%s (error reading sharing settings: %v)", template.Name, err))
			continue
		}
		shares[template.Slug] = share
	}

	refs, processErrors, filtered := c.processReferences()
	errorsFound = append(errorsFound, processErrors...)

	for slug := range published {
		share, shareLoaded := shares[slug]
		if !shareLoaded {
			continue
		}
		sharedToCurrentSpace := share.SharedToAllSpaces || contains(share.IndividuallySharedSpaceIDs, currentSpaceID)
		if !sharedToCurrentSpace {
			unusedFindings = append(unusedFindings, formatUnusedTemplate(slug, share, spaceNames, currentSpaceID, false))
			continue
		}
		if hasReference(refs[slug]) {
			continue
		}
		if filtered || len(processErrors) > 0 {
			continue
		}
		unusedFindings = append(unusedFindings, formatUnusedTemplate(slug, share, spaceNames, currentSpaceID, true))
	}

	pinnedFindings, pinErrors := c.checkPinnedVersions(refs, published, summaries)
	errorsFound = append(errorsFound, pinErrors...)

	sort.Strings(unusedFindings)
	sort.Strings(pinnedFindings)
	sort.Strings(errorsFound)
	description := ""
	if len(unusedFindings) > 0 {
		description = "The following published Platform Hub process templates are not used by any deployment process:\n" + strings.Join(unusedFindings, "\n")
	}
	if len(pinnedFindings) > 0 {
		if description != "" {
			description += "\n"
		}
		description += "The following projects pin a Platform Hub process template version that is missing or behind the latest release:\n" + strings.Join(pinnedFindings, "\n")
	}
	if filtered {
		if description != "" {
			description += "\n"
		}
		description += "Project filters are configured; unused-template findings are limited to conclusions independent of the filtered projects."
	}
	if len(processErrors) > 0 {
		if description != "" {
			description += "\n"
		}
		description += "Deployment-process coverage is incomplete; templates without a reference were not reported as unused."
	}
	if len(errorsFound) > 0 {
		if description != "" {
			description += "\n"
		}
		description += "Errors:\n" + strings.Join(errorsFound, "\n")
		return checks.NewOctopusCheckResultImpl(description, c.Id(), "", checks.Error, checks.Organization), nil
	}
	if len(unusedFindings)+len(pinnedFindings) > 0 {
		return checks.NewOctopusCheckResultImpl(description, c.Id(), "", checks.Warning, checks.Organization), nil
	}
	if filtered {
		return checks.NewOctopusCheckResultImpl(description, c.Id(), "", checks.Warning, checks.Organization), nil
	}
	return checks.NewOctopusCheckResultImpl(
		"All published Platform Hub process templates are used by deployment processes",
		c.Id(),
		"",
		checks.Ok,
		checks.Organization), nil
}

func (c processTemplatesUsedCheck) processReferences() (map[string][]templateReference, []string, bool) {
	result := make(map[string][]templateReference)
	errorsFound := make([]string, 0)
	cfg := c.service.config
	filtered := cfg != nil && (len(cfg.ExcludeProjects) > 0 ||
		len(cfg.ExcludeProjectsExcept) > 0 || len(cfg.ExcludeProjectsRegex) > 0)

	projects, err := client_wrapper.GetProjects(0, c.service.client, c.service.client.GetSpaceID())
	if err != nil {
		return result, []string{"Failed to list projects in the audited space: " + err.Error()}, filtered
	}

	excludeRegexes := make([]*regexp.Regexp, 0)
	if cfg != nil {
		for _, pattern := range cfg.ExcludeProjectsRegex {
			exclude, err := regexp.Compile(pattern)
			if err != nil {
				errorsFound = append(errorsFound, fmt.Sprintf("Invalid excludeProjectsRegex %q: %v", pattern, err))
				continue
			}
			excludeRegexes = append(excludeRegexes, exclude)
		}
	}

	for _, project := range projects {
		if project == nil {
			continue
		}
		if project.IsDisabled || isProjectExcluded(project.Name, cfg, excludeRegexes) {
			continue
		}
		process, err := getProjectDeploymentProcess(c.service.client, project)
		if err != nil {
			errorsFound = append(errorsFound, fmt.Sprintf("%s (failed to read deployment process: %v)", project.Name, err))
			continue
		}
		if process == nil {
			continue
		}
		for _, step := range process.Steps {
			if step == nil {
				continue
			}
			for _, action := range step.Actions {
				if action == nil {
					continue
				}
				if action.IsDisabled || action.ActionType != processTemplateActionType {
					continue
				}
				slug := ""
				if property, ok := action.Properties[processTemplateReferenceSlugProperty]; ok {
					slug = property.Value
				}
				if slug == "" {
					continue
				}
				versionMask := ""
				if property, ok := action.Properties[processTemplateReferenceVersionMaskProperty]; ok {
					versionMask = property.Value
				}
				result[slug] = append(result[slug], templateReference{
					project:     project.Name,
					versionMask: versionMask,
				})
			}
		}
	}
	return result, errorsFound, filtered
}

func getProjectDeploymentProcess(octopusClient *client.Client, project *projectresources.Project) (*deployments.DeploymentProcess, error) {
	if project.IsVersionControlled {
		gitSettings, ok := project.PersistenceSettings.(projectresources.GitPersistenceSettings)
		if !ok {
			return nil, fmt.Errorf("project has no Git persistence settings")
		}
		process, err := deployments.GetDeploymentProcessByGitRef(
			octopusClient,
			octopusClient.GetSpaceID(),
			project,
			gitSettings.DefaultBranch())
		if isMissingProcess(err) {
			return nil, nil
		}
		return process, err
	}
	if project.DeploymentProcessID == "" {
		return nil, nil
	}
	process, err := deployments.GetDeploymentProcessByID(
		octopusClient,
		octopusClient.GetSpaceID(),
		project.DeploymentProcessID)
	if isMissingProcess(err) {
		return nil, nil
	}
	return process, err
}

func isMissingProcess(err error) bool {
	if apiError, ok := err.(*core.APIError); ok {
		return apiError.StatusCode == 404
	}
	return false
}

func isProjectExcluded(name string, cfg *config.OctolintConfig, excludeRegexes []*regexp.Regexp) bool {
	if cfg == nil {
		return false
	}
	defaultExcluder := excluder.DefaultExcluder{}
	if defaultExcluder.IsResourceExcluded(name, false, cfg.ExcludeProjects, cfg.ExcludeProjectsExcept) {
		return true
	}
	for _, exclude := range excludeRegexes {
		if exclude.MatchString(name) {
			return true
		}
	}
	return false
}

func formatUnusedTemplate(slug string, share spaceShare, spaceNames map[string]string, currentSpaceID string, currentSpaceWasScanned bool) string {
	if !share.SharedToAllSpaces && len(share.IndividuallySharedSpaceIDs) == 0 {
		return slug + " (not shared to any space)"
	}

	shareDescription := "shared to all spaces"
	if !share.SharedToAllSpaces {
		sharedSpaces := make([]string, 0, len(share.IndividuallySharedSpaceIDs))
		for _, spaceID := range share.IndividuallySharedSpaceIDs {
			name := spaceNames[spaceID]
			if name == "" {
				name = spaceID
			}
			if spaceID != currentSpaceID {
				name += " [not audited]"
			}
			sharedSpaces = append(sharedSpaces, name)
		}
		sort.Strings(sharedSpaces)
		shareDescription = "shared to " + strings.Join(sharedSpaces, ", ")
	}

	if currentSpaceWasScanned {
		if !share.SharedToAllSpaces && everySharedSpaceWasScanned(share.IndividuallySharedSpaceIDs, currentSpaceID) {
			return fmt.Sprintf("%s (%s; no references)", slug, shareDescription)
		}
		if spaceName := spaceNames[currentSpaceID]; spaceName != "" {
			return fmt.Sprintf("%s (%s; no references in audited space %s)", slug, shareDescription, spaceName)
		}
		return fmt.Sprintf("%s (%s; no references in audited space %s)", slug, shareDescription, currentSpaceID)
	}
	if spaceName := spaceNames[currentSpaceID]; spaceName != "" {
		return fmt.Sprintf("%s (%s; no references in audited space %s)", slug, shareDescription, spaceName)
	}
	return fmt.Sprintf("%s (%s; no references in audited space %s)", slug, shareDescription, currentSpaceID)
}

func everySharedSpaceWasScanned(spaceIDs []string, currentSpaceID string) bool {
	if len(spaceIDs) == 0 {
		return false
	}
	for _, spaceID := range spaceIDs {
		if spaceID != currentSpaceID {
			return false
		}
	}
	return true
}

func hasReference(references []templateReference) bool {
	return len(references) > 0
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

func (c processTemplatesUsedCheck) checkPinnedVersions(
	references map[string][]templateReference,
	published map[string]processTemplate,
	summaries map[string]versionSummary,
) ([]string, []string) {
	findings := make([]string, 0)
	errorsFound := make([]string, 0)
	for slug, templateReferences := range references {
		template, ok := published[slug]
		if !ok {
			continue
		}
		latest := summaries[slug].LatestStable
		seen := make(map[string]bool)
		for _, reference := range templateReferences {
			mask := reference.versionMask
			if mask == "" {
				continue
			}
			key := reference.project + "\x00" + mask
			if seen[key] {
				continue
			}
			seen[key] = true
			pinned, err := c.service.getTemplateVersionSummary(slug, mask)
			if err != nil {
				errorsFound = append(errorsFound, fmt.Sprintf("%s (%s, mask %s; error resolving version: %v)", reference.project, template.Slug, mask, err))
				continue
			}
			switch {
			case !pinned.HasVersions:
				findings = append(findings, fmt.Sprintf("%s (%s, mask %s: no published version matches)", reference.project, slug, mask))
				continue
			case pinned.LatestStable == "":
				findings = append(findings, fmt.Sprintf("%s (%s, mask %s: pre-release only)", reference.project, slug, mask))
				continue
			}

			behind, err := isBehindLatest(pinned.LatestStable, latest, mask)
			if err != nil {
				errorsFound = append(errorsFound, fmt.Sprintf("%s (%s, mask %s; error comparing versions: %v)", reference.project, slug, mask, err))
				continue
			}
			if behind {
				findings = append(findings, fmt.Sprintf("%s (%s, mask %s → %s, latest %s: behind latest)", reference.project, slug, mask, pinned.LatestStable, latest))
			}
		}
	}
	sort.Strings(findings)
	sort.Strings(errorsFound)
	return findings, errorsFound
}

func isBehindLatest(pinned, latest, versionMask string) (bool, error) {
	if strings.Contains(strings.ToUpper(versionMask), "X") {
		pinnedMajor, err := versionMajor(pinned)
		if err != nil {
			return false, err
		}
		latestMajor, err := versionMajor(latest)
		if err != nil {
			return false, err
		}
		return latestMajor > pinnedMajor, nil
	}
	comparison, err := compareVersions(pinned, latest)
	if err != nil {
		return false, err
	}
	return comparison < 0, nil
}

func versionMajor(version string) (int, error) {
	parts := strings.SplitN(strings.TrimPrefix(version, "v"), ".", 2)
	if len(parts) == 0 {
		return 0, fmt.Errorf("invalid version %q", version)
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, fmt.Errorf("invalid version %q", version)
	}
	return major, nil
}

func compareVersions(left, right string) (int, error) {
	leftParts, leftPreRelease, err := parseVersion(left)
	if err != nil {
		return 0, err
	}
	rightParts, rightPreRelease, err := parseVersion(right)
	if err != nil {
		return 0, err
	}
	width := len(leftParts)
	if len(rightParts) > width {
		width = len(rightParts)
	}
	for i := 0; i < width; i++ {
		leftPart, rightPart := 0, 0
		if i < len(leftParts) {
			leftPart = leftParts[i]
		}
		if i < len(rightParts) {
			rightPart = rightParts[i]
		}
		if leftPart < rightPart {
			return -1, nil
		}
		if leftPart > rightPart {
			return 1, nil
		}
	}
	switch {
	case leftPreRelease == "" && rightPreRelease != "":
		return 1, nil
	case leftPreRelease != "" && rightPreRelease == "":
		return -1, nil
	case leftPreRelease < rightPreRelease:
		return -1, nil
	case leftPreRelease > rightPreRelease:
		return 1, nil
	default:
		return 0, nil
	}
}

func parseVersion(version string) ([]int, string, error) {
	version = strings.TrimPrefix(version, "v")
	version = strings.SplitN(version, "+", 2)[0]
	parts := strings.SplitN(version, "-", 2)
	numericParts := strings.Split(parts[0], ".")
	parsed := make([]int, len(numericParts))
	for i, part := range numericParts {
		value, err := strconv.Atoi(part)
		if err != nil {
			return nil, "", fmt.Errorf("invalid version %q", version)
		}
		parsed[i] = value
	}
	preRelease := ""
	if len(parts) == 2 {
		preRelease = parts[1]
	}
	return parsed, preRelease, nil
}
