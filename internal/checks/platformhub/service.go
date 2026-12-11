package platformhub

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/client"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/newclient"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/config"
	"go.uber.org/zap"
)

const (
	OctoLintPlatformHubPolicyCount               = "OctoLintPlatformHubPolicyCount"
	OctoLintPlatformHubPoliciesEnabled           = "OctoLintPlatformHubPoliciesEnabled"
	OctoLintPlatformHubProcessTemplateCount      = "OctoLintPlatformHubProcessTemplateCount"
	OctoLintPlatformHubProcessTemplatesPublished = "OctoLintPlatformHubProcessTemplatesPublished"
	OctoLintPlatformHubProcessTemplatesUsed      = "OctoLintPlatformHubProcessTemplatesUsed"
	platformHubPageSize                          = 1000
	processTemplateVersionPageSize               = 1
	processTemplateReferenceSlugProperty         = "Octopus.Action.ProcessTemplate.Reference.Slug"
	processTemplateReferenceVersionMaskProperty  = "Octopus.Action.ProcessTemplate.Reference.VersionMask"
	processTemplateActionType                    = "Octopus.ProcessTemplate"
)

type policy struct {
	Name string `json:"Name"`
	Slug string `json:"Slug"`
}

type processTemplate struct {
	Name string `json:"Name"`
	Slug string `json:"Slug"`
}

type versionControl struct {
	DefaultBranch string `json:"DefaultBranch"`
}

type policyCollection struct {
	Policies        []policy `json:"Policies"`
	TotalItemsCount int      `json:"TotalItemsCount"`
}

type processTemplateCollection struct {
	ProcessTemplates []processTemplate `json:"ProcessTemplates"`
	TotalResults     int               `json:"TotalResults"`
}

type policyVersionCollection struct {
	Items        []policyVersion `json:"Items"`
	TotalResults int             `json:"TotalResults"`
}

type policyVersion struct {
	Version  string `json:"Version"`
	IsActive bool   `json:"IsActive"`
}

type processTemplateVersion struct {
	Version       string `json:"Version"`
	PublishedDate string `json:"PublishedDate"`
	IsPreRelease  bool   `json:"IsPreRelease"`
}

type spaceShare struct {
	SharedToAllSpaces          bool     `json:"SharedToAllSpaces"`
	IndividuallySharedSpaceIDs []string `json:"IndividuallySharedSpaceIds"`
}

type spaceSummary struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

type spaceCollection struct {
	Items           []spaceSummary `json:"Items"`
	TotalResults    int            `json:"TotalResults"`
	TotalItemsCount int            `json:"TotalItemsCount"`
}

type versionSummary struct {
	LatestStable string
	LatestSeen   string
	HasVersions  bool
}

type Service struct {
	client *client.Client
	config *config.OctolintConfig

	branchOnce sync.Once
	branch     string
	branchErr  error

	policiesOnce sync.Once
	policies     []policy
	policiesErr  error

	templatesOnce sync.Once
	templates     []processTemplate
	templatesErr  error

	policyVersions   keyedCache[[]policyVersion]
	templateVersions keyedCache[versionSummary]
	shares           keyedCache[spaceShare]
}

type cacheEntry[T any] struct {
	once  sync.Once
	value T
	err   error
}

type keyedCache[T any] struct {
	mu      sync.Mutex
	entries map[string]*cacheEntry[T]
}

func (c *keyedCache[T]) get(key string, load func() (T, error)) (T, error) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]*cacheEntry[T])
	}
	entry, ok := c.entries[key]
	if !ok {
		entry = &cacheEntry[T]{}
		c.entries[key] = entry
	}
	c.mu.Unlock()

	entry.once.Do(func() {
		entry.value, entry.err = load()
	})
	return entry.value, entry.err
}

func NewChecks(octopusClient *client.Client, cfg *config.OctolintConfig) []checks.OctopusCheck {
	service := &Service{client: octopusClient, config: cfg}
	return []checks.OctopusCheck{
		policyCountCheck{service: service},
		policiesEnabledCheck{service: service},
		processTemplateCountCheck{service: service},
		processTemplatesPublishedCheck{service: service},
		processTemplatesUsedCheck{service: service},
	}
}

func (s *Service) gitRef() (string, error) {
	s.branchOnce.Do(func() {
		resource, err := get[versionControl](s, "/api/platformhub/versioncontrol", nil)
		if err != nil {
			s.branchErr = fmt.Errorf("failed to get the Platform Hub default branch: %w", err)
			return
		}
		if strings.TrimSpace(resource.DefaultBranch) == "" {
			s.branchErr = errors.New("Platform Hub version control has no default branch configured")
			return
		}
		s.branch = resource.DefaultBranch
	})
	return s.branch, s.branchErr
}

func (s *Service) getPolicies() ([]policy, error) {
	s.policiesOnce.Do(func() {
		gitRef, err := s.gitRef()
		if err != nil {
			s.policiesErr = err
			return
		}

		var policies []policy
		for skip := 0; ; {
			query := url.Values{
				"take": {strconv.Itoa(platformHubPageSize)},
				"skip": {strconv.Itoa(skip)},
			}
			page, err := get[policyCollection](s, "/api/platformhub/"+url.PathEscape(gitRef)+"/policies", query)
			if err != nil {
				s.policiesErr = fmt.Errorf("failed to get Platform Hub policies: %w", err)
				return
			}
			policies = append(policies, page.Policies...)
			skip += len(page.Policies)
			if len(page.Policies) == 0 || skip >= page.TotalItemsCount {
				break
			}
		}
		s.policies = policies
	})
	return s.policies, s.policiesErr
}

func (s *Service) getProcessTemplates() ([]processTemplate, error) {
	s.templatesOnce.Do(func() {
		gitRef, err := s.gitRef()
		if err != nil {
			s.templatesErr = err
			return
		}

		var templates []processTemplate
		for skip := 0; ; {
			query := url.Values{
				"take": {strconv.Itoa(platformHubPageSize)},
				"skip": {strconv.Itoa(skip)},
			}
			page, err := get[processTemplateCollection](s, "/api/platformhub/"+url.PathEscape(gitRef)+"/processtemplates", query)
			if err != nil {
				s.templatesErr = fmt.Errorf("failed to get Platform Hub process templates: %w", err)
				return
			}
			templates = append(templates, page.ProcessTemplates...)
			skip += len(page.ProcessTemplates)
			if len(page.ProcessTemplates) == 0 || skip >= page.TotalResults {
				break
			}
		}
		s.templates = templates
	})
	return s.templates, s.templatesErr
}

func (s *Service) getPolicyVersions(slug string) ([]policyVersion, error) {
	return s.policyVersions.get(slug, func() ([]policyVersion, error) {
		var versions []policyVersion
		for skip := 0; ; {
			query := url.Values{
				"take": {strconv.Itoa(platformHubPageSize)},
				"skip": {strconv.Itoa(skip)},
			}
			page, err := get[policyVersionCollection](s, "/api/platformhub/policies/"+url.PathEscape(slug)+"/versions/v2", query)
			if err != nil {
				return nil, err
			}
			versions = append(versions, page.Items...)
			skip += len(page.Items)
			if len(page.Items) == 0 || skip >= page.TotalResults {
				break
			}
		}
		return versions, nil
	})
}

func (s *Service) getTemplateVersionSummary(slug, versionMask string) (versionSummary, error) {
	cacheKey := slug + "\x00" + versionMask
	return s.templateVersions.get(cacheKey, func() (versionSummary, error) {
		summary := versionSummary{}
		for skip := 0; ; skip++ {
			query := url.Values{
				"take": {strconv.Itoa(processTemplateVersionPageSize)},
				"skip": {strconv.Itoa(skip)},
			}
			if versionMask != "" {
				query.Set("versionMask", versionMask)
			}
			versions, err := get[[]processTemplateVersion](
				s,
				"/api/platformhub/processtemplates/"+url.PathEscape(slug)+"/versions",
				query)
			if err != nil {
				return versionSummary{}, err
			}
			if len(versions) == 0 {
				break
			}
			if !summary.HasVersions {
				summary.LatestSeen = versions[0].Version
				summary.HasVersions = true
			}
			if !versions[0].IsPreRelease {
				summary.LatestStable = versions[0].Version
				break
			}
		}
		return summary, nil
	})
}

func (s *Service) getShare(slug string) (spaceShare, error) {
	return s.shares.get(slug, func() (spaceShare, error) {
		return get[spaceShare](
			s,
			"/api/platformhub/processtemplates/"+url.PathEscape(slug)+"/share",
			nil)
	})
}

func (s *Service) getSpaces() ([]spaceSummary, error) {
	var spaces []spaceSummary
	for skip := 0; ; {
		query := url.Values{
			"take": {strconv.Itoa(platformHubPageSize)},
			"skip": {strconv.Itoa(skip)},
		}
		page, err := get[spaceCollection](s, "/api/spaces", query)
		if err != nil {
			return nil, err
		}
		spaces = append(spaces, page.Items...)
		skip += len(page.Items)
		total := page.TotalResults
		if page.TotalItemsCount > total {
			total = page.TotalItemsCount
		}
		if len(page.Items) == 0 || total == 0 || skip >= total {
			break
		}
	}
	return spaces, nil
}

func get[T any](s *Service, path string, query url.Values) (T, error) {
	var zero T
	if s.client == nil {
		return zero, errors.New("octoclient is nil")
	}

	session := s.client.HttpSession()
	requestURL := strings.TrimRight(session.BaseURL.String(), "/") + path
	if len(query) > 0 {
		requestURL += "?" + query.Encode()
	}
	response, err := newclient.Get[T](session, requestURL)
	if err != nil {
		return zero, err
	}
	if response == nil {
		return zero, errors.New("empty Platform Hub API response")
	}
	return *response, nil
}

func failureResult(id, message string) checks.OctopusCheckResult {
	return checks.NewOctopusCheckResultImpl(message, id, "", checks.Error, checks.Organization)
}

func logStart(id string) func() {
	zap.L().Debug("Starting check " + id)
	return func() {
		zap.L().Debug("Ended check " + id)
	}
}
