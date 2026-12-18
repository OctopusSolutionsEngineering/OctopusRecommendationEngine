package organization

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/client"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/core"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/deployments"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/newclient"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/projects"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/resources"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/client_wrapper"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/config"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/excluder"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
)

const (
	OctoLintProcessTemplateCandidates = "OctoLintProcessTemplateCandidates"
	deploymentProcessBatchSize        = 1000
	processTemplateReferenceSlug      = "Octopus.Action.ProcessTemplate.Reference.Slug"
	processTemplateActionTemplateID   = "Octopus.Action.Template.Id"
)

var processActionFriendlyNames = map[string]string{
	"Octopus.Script":                     "Run a Script",
	"Octopus.TentaclePackage":            "Deploy a Package",
	"Octopus.IIS":                        "Deploy to IIS",
	"Octopus.WindowsService":             "Deploy a Windows Service",
	"Octopus.Manual":                     "Manual Intervention Required",
	"Octopus.Email":                      "Send an Email",
	"Octopus.HealthCheck":                "Health Check",
	"Octopus.DeployRelease":              "Deploy a Release",
	"Octopus.TransferPackage":            "Transfer a Package",
	"Octopus.Nginx":                      "Deploy to NGINX",
	"Octopus.JavaArchive":                "Deploy Java Archive",
	"Octopus.AzureAppService":            "Deploy an Azure App Service",
	"Octopus.AzurePowerShell":            "Run an Azure Script",
	"Octopus.AzureResourceGroup":         "Deploy an Azure Resource Manager template",
	"Octopus.AwsRunScript":               "Run an AWS CLI Script",
	"Octopus.AwsRunCloudFormation":       "Deploy an AWS CloudFormation template",
	"Octopus.AwsUploadS3":                "Upload a package to an AWS S3 bucket",
	"aws-ecs":                            "Deploy Amazon ECS Service",
	"aws-ecs-update-service":             "Update Amazon ECS Service",
	"Octopus.KubernetesDeployRawYaml":    "Deploy raw Kubernetes YAML",
	"Octopus.KubernetesDeployContainers": "Deploy Kubernetes containers",
	"Octopus.KubernetesRunScript":        "Run a kubectl script",
	"Octopus.Kubernetes.Kustomize":       "Kustomize",
	"Octopus.HelmChartUpgrade":           "Upgrade a Helm Chart",
	"Octopus.TerraformApply":             "Apply a Terraform template",
	"Octopus.TerraformDestroy":           "Destroy Terraform resources",
	"Octopus.TerraformPlan":              "Plan to apply a Terraform template",
	"Octopus.DockerRun":                  "Run a Docker Container",
	"Octopus.TomcatDeploy":               "Deploy to Tomcat via Manager",
	"Octopus.WildFlyDeploy":              "Deploy to WildFly or EAP",
	"Octopus.Certificate.Import":         "Import Certificate",
}

type OctopusProcessTemplateCandidatesCheck struct {
	client       *client.Client
	config       *config.OctolintConfig
	errorHandler checks.OctopusClientErrorHandler
}

func NewOctopusProcessTemplateCandidatesCheck(client *client.Client, cfg *config.OctolintConfig, errorHandler checks.OctopusClientErrorHandler) OctopusProcessTemplateCandidatesCheck {
	return OctopusProcessTemplateCandidatesCheck{client: client, config: cfg, errorHandler: errorHandler}
}

func (c OctopusProcessTemplateCandidatesCheck) Id() string {
	return OctoLintProcessTemplateCandidates
}

func (c OctopusProcessTemplateCandidatesCheck) Execute(concurrency int) (checks.OctopusCheckResult, error) {
	if c.client == nil {
		return nil, errors.New("octoclient is nil")
	}

	zap.L().Debug("Starting check " + c.Id())
	defer func() {
		zap.L().Debug("Ended check " + c.Id())
	}()

	if c.config == nil {
		return nil, errors.New("octolint config is nil")
	}

	projectList, err := client_wrapper.GetProjectsWithFilter(
		c.client,
		c.client.GetSpaceID(),
		c.config.ExcludeProjectsExcept,
		c.config.ExcludeProjects,
		0)
	if err != nil {
		return c.errorHandler.HandleError(c.Id(), checks.Organization, err)
	}

	excludeRegexes := make([]*regexp.Regexp, 0, len(c.config.ExcludeProjectsRegex))
	for _, pattern := range c.config.ExcludeProjectsRegex {
		compiled, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("invalid excludeProjectsRegex %q: %w", pattern, err)
		}
		excludeRegexes = append(excludeRegexes, compiled)
	}

	projectsToCheck := make([]*projects.Project, 0, len(projectList))
	defaultExcluder := excluder.DefaultExcluder{}
	for _, project := range projectList {
		if project.IsDisabled || defaultExcluder.IsResourceExcluded(
			project.Name,
			false,
			c.config.ExcludeProjects,
			c.config.ExcludeProjectsExcept) {
			continue
		}
		excluded := false
		for _, pattern := range excludeRegexes {
			if pattern.MatchString(project.Name) {
				excluded = true
				break
			}
		}
		if !excluded {
			projectsToCheck = append(projectsToCheck, project)
		}
	}

	processesByProject, err := c.getDeploymentProcesses(projectsToCheck, concurrency)
	if err != nil {
		return c.errorHandler.HandleError(c.Id(), checks.Organization, err)
	}

	actionTemplateNames, err := c.getActionTemplateNames(processesByProject)
	if err != nil {
		return c.errorHandler.HandleError(c.Id(), checks.Organization, err)
	}

	projectTokens := make([]processCandidate, 0, len(projectsToCheck))
	for _, project := range projectsToCheck {
		process := processesByProject[project.ID]
		tokens := []processToken{}
		if process != nil {
			tokens = deploymentProcessTokens(process, actionTemplateNames)
		}
		projectTokens = append(projectTokens, processCandidate{name: project.Name, tokens: tokens})
	}

	minSteps := c.config.MinTemplateSteps
	threshold := c.config.ProcessSimilarityThreshold
	compared, groups, skipped := findProcessCandidateGroups(projectTokens, threshold, minSteps)
	if len(groups) == 0 {
		message := fmt.Sprintf(
			"No groups of projects with similar deployment processes found\n# compared %d projects; skipped %d with fewer than %d steps; threshold %.0f%%",
			compared,
			skipped,
			minSteps,
			threshold*100)
		return checks.NewOctopusCheckResultImpl(message, c.Id(), "", checks.Ok, checks.Organization), nil
	}

	lines := []string{
		"The following projects run the same steps in roughly the same order. Consider moving the shared steps into a process template:",
	}
	for _, group := range groups {
		steps := fmt.Sprint(group.minSteps)
		if group.minSteps != group.maxSteps {
			steps = fmt.Sprintf("%d-%d", group.minSteps, group.maxSteps)
		}
		similarity := fmt.Sprintf("%.0f%%", group.minSimilarity*100)
		if group.minSimilarity != group.maxSimilarity {
			similarity = fmt.Sprintf("%.0f%%-%.0f%%", group.minSimilarity*100, group.maxSimilarity*100)
		}
		lines = append(lines, fmt.Sprintf(
			"%s (%d projects, %s steps, %s similar; shared: %s)",
			strings.Join(group.projects, ", "),
			len(group.projects),
			steps,
			similarity,
			strings.Join(group.commonSteps, " > ")))
	}
	lines = append(lines, fmt.Sprintf(
		"# compared %d projects; skipped %d with fewer than %d steps; threshold %.0f%%",
		compared,
		skipped,
		minSteps,
		threshold*100))
	return checks.NewOctopusCheckResultImpl(strings.Join(lines, "\n"), c.Id(), "", checks.Warning, checks.Organization), nil
}

func (c OctopusProcessTemplateCandidatesCheck) getDeploymentProcesses(projectList []*projects.Project, concurrency int) (map[string]*deployments.DeploymentProcess, error) {
	processesByProject := make(map[string]*deployments.DeploymentProcess, len(projectList))
	databaseProjects := make([]*projects.Project, 0, len(projectList))
	versionControlledProjects := make([]*projects.Project, 0)
	for _, project := range projectList {
		if project.IsVersionControlled {
			versionControlledProjects = append(versionControlledProjects, project)
		} else if project.DeploymentProcessID != "" {
			databaseProjects = append(databaseProjects, project)
		}
	}

	for start := 0; start < len(databaseProjects); start += deploymentProcessBatchSize {
		end := min(start+deploymentProcessBatchSize, len(databaseProjects))
		batch := databaseProjects[start:end]
		processIDs := make([]string, 0, len(batch))
		projectByProcessID := make(map[string]string, len(batch))
		for _, project := range batch {
			processIDs = append(processIDs, project.DeploymentProcessID)
			projectByProcessID[project.DeploymentProcessID] = project.ID
		}

		query := url.Values{
			"ids":  {strings.Join(processIDs, ",")},
			"take": {fmt.Sprint(deploymentProcessBatchSize)},
		}
		session := c.client.HttpSession()
		requestURL := strings.TrimRight(session.BaseURL.String(), "/") +
			"/api/" + url.PathEscape(c.client.GetSpaceID()) + "/deploymentprocesses?" + query.Encode()
		response, err := newclient.Get[resources.Resources[*deployments.DeploymentProcess]](session, requestURL)
		if err != nil {
			return nil, err
		}
		for _, process := range response.Items {
			projectID := process.ProjectID
			if projectID == "" {
				projectID = projectByProcessID[process.ID]
			}
			if projectID != "" {
				processesByProject[projectID] = process
			}
		}
	}

	if concurrency < 1 {
		concurrency = 1
	}
	var group errgroup.Group
	group.SetLimit(concurrency)
	var processMutex sync.Mutex
	for _, project := range versionControlledProjects {
		project := project
		group.Go(func() error {
			gitSettings, ok := project.PersistenceSettings.(projects.GitPersistenceSettings)
			if !ok {
				return fmt.Errorf("project %q is version controlled but has no Git persistence settings", project.Name)
			}
			process, err := deployments.GetDeploymentProcessByGitRef(
				c.client,
				c.client.GetSpaceID(),
				project,
				gitSettings.DefaultBranch())
			if err != nil {
				var apiError *core.APIError
				if errors.As(err, &apiError) && apiError.StatusCode == 404 {
					return nil
				}
				return err
			}
			processMutex.Lock()
			processesByProject[project.ID] = process
			processMutex.Unlock()
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}

	return processesByProject, nil
}

func (c OctopusProcessTemplateCandidatesCheck) getActionTemplateNames(processesByProject map[string]*deployments.DeploymentProcess) (map[string]string, error) {
	hasTemplateActions := false
	for _, process := range processesByProject {
		for _, step := range process.Steps {
			if step == nil {
				continue
			}
			for _, action := range step.Actions {
				if action != nil && !action.IsDisabled && actionTemplateID(action) != "" {
					hasTemplateActions = true
					break
				}
			}
		}
	}
	if !hasTemplateActions {
		return map[string]string{}, nil
	}

	actionTemplates, err := c.client.ActionTemplates.GetAll()
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(actionTemplates))
	for _, actionTemplate := range actionTemplates {
		names[actionTemplate.ID] = actionTemplate.Name
	}
	return names, nil
}

func actionTemplateID(action *deployments.DeploymentAction) string {
	if action == nil {
		return ""
	}
	if property, ok := action.Properties[processTemplateActionTemplateID]; ok {
		return property.Value
	}
	return ""
}

type processToken struct {
	kind  string
	value string
	label string
}

type processCandidate struct {
	name   string
	tokens []processToken
}

func deploymentProcessTokens(process *deployments.DeploymentProcess, actionTemplateNames map[string]string) []processToken {
	tokens := make([]processToken, 0)
	if process == nil {
		return tokens
	}
	for _, step := range process.Steps {
		if step == nil {
			continue
		}
		for _, action := range step.Actions {
			if action == nil || action.IsDisabled {
				continue
			}
			if templateID := actionTemplateID(action); templateID != "" {
				templateName := actionTemplateNames[templateID]
				if templateName == "" {
					templateName = templateID
				}
				tokens = append(tokens, processToken{kind: "template", value: templateID, label: templateName})
				continue
			}
			if action.ActionType == "Octopus.ProcessTemplate" {
				if property, ok := action.Properties[processTemplateReferenceSlug]; ok && property.Value != "" {
					slug := property.Value
					tokens = append(tokens, processToken{kind: "process", value: slug, label: "Process template: " + slug})
					continue
				}
			}
			actionType := action.ActionType
			if actionType == "" {
				actionType = "unknown"
			}
			label := processActionFriendlyNames[actionType]
			if label == "" {
				label = actionType
			}
			tokens = append(tokens, processToken{kind: "type", value: actionType, label: label})
		}
	}
	return tokens
}

type processCandidateGroup struct {
	projects      []string
	minSimilarity float64
	maxSimilarity float64
	minSteps      int
	maxSteps      int
	commonSteps   []string
}

func findProcessCandidateGroups(projects []processCandidate, threshold float64, minSteps int) (int, []processCandidateGroup, int) {
	items := make([]processCandidate, 0, len(projects))
	for _, project := range projects {
		if len(project.tokens) >= minSteps {
			items = append(items, project)
		}
	}
	skipped := len(projects) - len(items)

	pairs := make([]processPair, 0, len(items)*(len(items)-1)/2)
	for i := 0; i < len(items); i++ {
		for j := i + 1; j < len(items); j++ {
			pairs = append(pairs, processPair{left: i, right: j, similarity: processSimilarity(items[i].tokens, items[j].tokens)})
		}
	}
	similarities := make(map[[2]int]float64, len(pairs))
	for _, pair := range pairs {
		similarities[[2]int{pair.left, pair.right}] = pair.similarity
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		return pairs[i].similarity > pairs[j].similarity
	})

	clusters := make([][]int, len(items))
	for i := range items {
		clusters[i] = []int{i}
	}
	for _, pair := range pairs {
		if pair.similarity < threshold {
			break
		}
		leftCluster := clusterContaining(clusters, pair.left)
		rightCluster := clusterContaining(clusters, pair.right)
		if leftCluster == rightCluster {
			continue
		}
		completeLink := true
		for _, left := range clusters[leftCluster] {
			for _, right := range clusters[rightCluster] {
				key := [2]int{left, right}
				if left > right {
					key = [2]int{right, left}
				}
				if similarities[key] < threshold {
					completeLink = false
					break
				}
			}
			if !completeLink {
				break
			}
		}
		if completeLink {
			clusters[leftCluster] = append(clusters[leftCluster], clusters[rightCluster]...)
			clusters = append(clusters[:rightCluster], clusters[rightCluster+1:]...)
		}
	}

	groups := make([]processCandidateGroup, 0)
	for _, cluster := range clusters {
		if len(cluster) < 2 {
			continue
		}
		common := items[cluster[0]].tokens
		for _, index := range cluster[1:] {
			common = longestCommonSubsequence(common, items[index].tokens)
		}
		if len(common) < minSteps || uniqueProcessTokenCount(common) < 2 {
			continue
		}

		group := processCandidateGroup{
			minSimilarity: 1,
			minSteps:      len(items[cluster[0]].tokens),
			maxSteps:      len(items[cluster[0]].tokens),
			commonSteps:   make([]string, 0, len(common)),
		}
		for _, token := range common {
			group.commonSteps = append(group.commonSteps, token.label)
		}
		for _, index := range cluster {
			group.projects = append(group.projects, items[index].name)
			group.minSteps = min(group.minSteps, len(items[index].tokens))
			group.maxSteps = max(group.maxSteps, len(items[index].tokens))
		}
		for _, left := range cluster {
			for _, right := range cluster {
				if left >= right {
					continue
				}
				value := processSimilarity(items[left].tokens, items[right].tokens)
				group.minSimilarity = min(group.minSimilarity, value)
				group.maxSimilarity = max(group.maxSimilarity, value)
			}
		}
		sort.Slice(group.projects, func(i, j int) bool {
			return strings.ToLower(group.projects[i]) < strings.ToLower(group.projects[j])
		})
		groups = append(groups, group)
	}
	sort.Slice(groups, func(i, j int) bool {
		if len(groups[i].projects) != len(groups[j].projects) {
			return len(groups[i].projects) > len(groups[j].projects)
		}
		if groups[i].minSimilarity != groups[j].minSimilarity {
			return groups[i].minSimilarity > groups[j].minSimilarity
		}
		return strings.ToLower(groups[i].projects[0]) < strings.ToLower(groups[j].projects[0])
	})
	return len(items), groups, skipped
}

type processPair struct {
	left       int
	right      int
	similarity float64
}

func clusterContaining(clusters [][]int, index int) int {
	for clusterIndex, cluster := range clusters {
		for _, item := range cluster {
			if item == index {
				return clusterIndex
			}
		}
	}
	return -1
}

func processSimilarity(a, b []processToken) float64 {
	if len(a)+len(b) == 0 {
		return 0
	}
	return 2 * float64(len(longestCommonSubsequence(a, b))) / float64(len(a)+len(b))
}

func longestCommonSubsequence(a, b []processToken) []processToken {
	rows := make([][]int, len(a)+1)
	for i := range rows {
		rows[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if sameProcessToken(a[i], b[j]) {
				rows[i][j] = rows[i+1][j+1] + 1
			} else {
				rows[i][j] = max(rows[i+1][j], rows[i][j+1])
			}
		}
	}
	common := make([]processToken, 0, rows[0][0])
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if sameProcessToken(a[i], b[j]) {
			common = append(common, a[i])
			i++
			j++
		} else if rows[i+1][j] >= rows[i][j+1] {
			i++
		} else {
			j++
		}
	}
	return common
}

func sameProcessToken(a, b processToken) bool {
	return a.kind == b.kind && a.value == b.value
}

func uniqueProcessTokenCount(tokens []processToken) int {
	unique := make(map[[2]string]struct{}, len(tokens))
	for _, token := range tokens {
		unique[[2]string{token.kind, token.value}] = struct{}{}
	}
	return len(unique)
}
