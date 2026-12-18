package security

import (
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/client"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/newclient"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/permissions"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/userroles"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/config"
	"go.uber.org/zap"
)

const (
	OctoLintAdminServiceAccounts      = "OctoLintAdminServiceAccounts"
	OctoLintAdminAgentServiceAccounts = "OctoLintAdminAgentServiceAccounts"
)

type adminServiceAccountAnalysis struct {
	once         sync.Once
	client       *client.Client
	errorHandler checks.OctopusClientErrorHandler
	findings     []adminServiceAccountFinding
	serviceCount int
	agentCount   int
	err          error
}

type adminServiceAccountFinding struct {
	user   securityUser
	level  adminAccessLevel
	spaces []string
	teams  []string
}

type adminSpace struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

type adminAccessLevel int

const (
	adminNone adminAccessLevel = iota
	adminSpaceLevel
	adminSystemManager
	adminSystemAdministrator
)

var systemManagerPermissions = map[string]struct{}{
	"ConfigureServer": {},
	"UserEdit":        {},
	"UserRoleEdit":    {},
	"TeamCreate":      {},
	"TeamEdit":        {},
	"SpaceCreate":     {},
	"SpaceEdit":       {},
	"SpaceDelete":     {},
}

type OctopusAdminServiceAccountsCheck struct {
	analysis *adminServiceAccountAnalysis
}

type OctopusAdminAgentServiceAccountsCheck struct {
	analysis *adminServiceAccountAnalysis
}

func NewOctopusAdminServiceAccountChecks(octopusClient *client.Client, _ *config.OctolintConfig, errorHandler checks.OctopusClientErrorHandler) (OctopusAdminServiceAccountsCheck, OctopusAdminAgentServiceAccountsCheck) {
	analysis := &adminServiceAccountAnalysis{client: octopusClient, errorHandler: errorHandler}
	return OctopusAdminServiceAccountsCheck{analysis: analysis}, OctopusAdminAgentServiceAccountsCheck{analysis: analysis}
}

func (o OctopusAdminServiceAccountsCheck) Id() string {
	return OctoLintAdminServiceAccounts
}

func (o OctopusAdminAgentServiceAccountsCheck) Id() string {
	return OctoLintAdminAgentServiceAccounts
}

func (o OctopusAdminServiceAccountsCheck) Execute(concurrency int) (checks.OctopusCheckResult, error) {
	return o.analysis.execute(o.Id(), false)
}

func (o OctopusAdminAgentServiceAccountsCheck) Execute(concurrency int) (checks.OctopusCheckResult, error) {
	return o.analysis.execute(o.Id(), true)
}

func (a *adminServiceAccountAnalysis) execute(checkID string, agentsOnly bool) (checks.OctopusCheckResult, error) {
	if a == nil || a.client == nil {
		return nil, errors.New("octoclient is nil")
	}

	zap.L().Debug("Starting check " + checkID)
	defer zap.L().Debug("Ended check " + checkID)

	a.once.Do(a.analyze)
	if a.err != nil {
		return a.errorHandler.HandleError(checkID, checks.Security, a.err)
	}

	if agentsOnly && a.agentCount == 0 {
		return checks.NewOctopusCheckResultImpl(
			"No AI agent service accounts found",
			checkID,
			"",
			checks.Ok,
			checks.Security), nil
	}

	findings := make([]adminServiceAccountFinding, 0)
	for _, finding := range a.findings {
		if !agentsOnly || finding.user.ServiceAccountType == "Agent" {
			findings = append(findings, finding)
		}
	}

	if len(findings) == 0 {
		if agentsOnly {
			return checks.NewOctopusCheckResultImpl(
				fmt.Sprintf("%d AI agent service account(s) checked, none with administrative access", a.agentCount),
				checkID,
				"",
				checks.Ok,
				checks.Security), nil
		}
		return checks.NewOctopusCheckResultImpl(
			"No service accounts with administrative access found",
			checkID,
			"",
			checks.Ok,
			checks.Security), nil
	}

	lines := make([]string, 0, len(findings))
	for _, finding := range findings {
		lines = append(lines, formatAdminServiceAccount(finding, !agentsOnly))
	}
	sort.Slice(lines, func(i, j int) bool {
		return strings.ToLower(lines[i]) < strings.ToLower(lines[j])
	})

	message := "The following service accounts have administrative access. Consider granting them only the roles they need:"
	if agentsOnly {
		message = "The following AI agent service accounts have administrative access. Restrict them to the narrowest roles they need:"
	}
	return checks.NewOctopusCheckResultImpl(
		message+"\n"+strings.Join(lines, "\n"),
		checkID,
		"",
		checks.Warning,
		checks.Security), nil
}

func (a *adminServiceAccountAnalysis) analyze() {
	query := url.Values{
		"isServiceAccount": {"true"},
		"skip":             {"0"},
		"take":             {fmt.Sprint(securityPageSize)},
	}
	users, err := getSecurityPages[securityUser](a.client, securityQueryPath("/api/users", query))
	if err != nil {
		a.err = err
		return
	}
	a.serviceCount = len(users)
	for _, user := range users {
		if user.ServiceAccountType == "Agent" {
			a.agentCount++
		}
	}
	if len(users) == 0 {
		return
	}

	spaces, err := getSecurityPages[adminSpace](a.client, securityQueryPath("/api/spaces", url.Values{
		"skip": {"0"},
		"take": {fmt.Sprint(securityPageSize)},
	}))
	if err != nil {
		a.err = err
		return
	}
	spaceNames := make(map[string]string, len(spaces))
	spaceIDs := make([]string, 0, len(spaces))
	for _, space := range spaces {
		spaceNames[space.ID] = space.Name
		spaceIDs = append(spaceIDs, space.ID)
	}
	sort.Strings(spaceIDs)

	for _, user := range users {
		finding, found, err := a.inspectUser(user, spaceIDs, spaceNames)
		if err != nil {
			if !a.errorHandler.ShouldContinue(err) {
				a.err = err
				return
			}
			continue
		}
		if found {
			a.findings = append(a.findings, finding)
		}
	}
}

func (a *adminServiceAccountAnalysis) inspectUser(user securityUser, spaceIDs []string, spaceNames map[string]string) (adminServiceAccountFinding, bool, error) {
	query := url.Values{"includeSystem": {"true"}}
	if len(spaceIDs) > 0 {
		query.Set("spaces", strings.Join(spaceIDs, ","))
	}
	path := "/api/users/" + url.PathEscape(user.ID) + "/permissions"
	permissionSet, err := newclient.Get[permissions.UserPermissionSet](a.client.HttpSession(), securityQueryPath(path, query))
	if err != nil {
		return adminServiceAccountFinding{}, false, err
	}

	level, adminSpaces := effectiveAdminAccess(permissionSet)
	if level == adminNone {
		return adminServiceAccountFinding{}, false, nil
	}

	teams, err := a.grantingTeams(permissionSet.Teams, level, adminSpaces)
	if err != nil {
		return adminServiceAccountFinding{}, false, err
	}
	spaceNamesForFinding := make([]string, 0, len(adminSpaces))
	if level == adminSpaceLevel {
		for spaceID := range adminSpaces {
			name := spaceNames[spaceID]
			if name == "" {
				name = spaceID
			}
			spaceNamesForFinding = append(spaceNamesForFinding, name)
		}
		sort.Slice(spaceNamesForFinding, func(i, j int) bool {
			return strings.ToLower(spaceNamesForFinding[i]) < strings.ToLower(spaceNamesForFinding[j])
		})
	}
	return adminServiceAccountFinding{
		user:   user,
		level:  level,
		spaces: spaceNamesForFinding,
		teams:  teams,
	}, true, nil
}

func effectiveAdminAccess(set *permissions.UserPermissionSet) (adminAccessLevel, map[string]struct{}) {
	systemPermissions := make(map[string]struct{}, len(set.SystemPermissions))
	for _, permission := range set.SystemPermissions {
		systemPermissions[permission] = struct{}{}
	}
	if _, ok := systemPermissions["AdministerSystem"]; ok {
		return adminSystemAdministrator, nil
	}
	for permission := range systemManagerPermissions {
		if _, ok := systemPermissions[permission]; ok {
			return adminSystemManager, nil
		}
	}

	spaceIDs := make(map[string]struct{})
	for _, restriction := range append(
		append([]permissions.UserPermissionRestriction{}, set.SpacePermissions.TeamCreate...),
		set.SpacePermissions.TeamEdit...,
	) {
		if restriction.SpaceID != "" {
			spaceIDs[restriction.SpaceID] = struct{}{}
		}
	}
	if len(spaceIDs) > 0 {
		return adminSpaceLevel, spaceIDs
	}
	return adminNone, nil
}

func (a *adminServiceAccountAnalysis) grantingTeams(teamReferences []permissions.ProjectedTeamReferenceDataItem, level adminAccessLevel, adminSpaces map[string]struct{}) ([]string, error) {
	teamNames := make([]string, 0)
	for _, team := range teamReferences {
		rolesPath := "/api/teams/" + url.PathEscape(team.ID) + "/scopeduserroles"
		scopedRoles, err := getSecurityPages[*userroles.ScopedUserRole](a.client, securityQueryPath(rolesPath, url.Values{
			"skip": {"0"},
			"take": {fmt.Sprint(securityPageSize)},
		}))
		if err != nil {
			if a.errorHandler.ShouldContinue(err) {
				continue
			}
			return nil, err
		}

		roleIDs := make([]string, 0, len(scopedRoles))
		teamRoleSpaces := make(map[string]map[string]struct{})
		for _, scopedRole := range scopedRoles {
			if scopedRole.UserRoleID == "" {
				continue
			}
			roleIDs = append(roleIDs, scopedRole.UserRoleID)
			spaces := teamRoleSpaces[scopedRole.UserRoleID]
			if spaces == nil {
				spaces = make(map[string]struct{})
				teamRoleSpaces[scopedRole.UserRoleID] = spaces
			}
			spaceID := scopedRole.SpaceID
			if spaceID == "" {
				spaceID = team.SpaceID
			}
			if spaceID != "" {
				spaces[spaceID] = struct{}{}
			}
		}
		roleIDs = uniqueSortedStrings(roleIDs)
		if len(roleIDs) == 0 {
			continue
		}
		rolePath := securityQueryPath("/api/userroles", url.Values{
			"ids":  {strings.Join(roleIDs, ",")},
			"skip": {"0"},
			"take": {fmt.Sprint(securityPageSize)},
		})
		roles, err := getSecurityPages[*userroles.UserRole](a.client, rolePath)
		if err != nil {
			if a.errorHandler.ShouldContinue(err) {
				continue
			}
			return nil, err
		}
		for _, role := range roles {
			if roleGrantsAdminLevel(role, level, teamRoleSpaces[role.ID], adminSpaces) {
				teamNames = append(teamNames, team.Name)
				break
			}
		}
	}
	return uniqueSortedStrings(teamNames), nil
}

func roleGrantsAdminLevel(role *userroles.UserRole, level adminAccessLevel, roleSpaces, adminSpaces map[string]struct{}) bool {
	switch level {
	case adminSystemAdministrator:
		return containsString(role.GrantedSystemPermissions, "AdministerSystem")
	case adminSystemManager:
		for _, permission := range role.GrantedSystemPermissions {
			if _, ok := systemManagerPermissions[permission]; ok {
				return true
			}
		}
	case adminSpaceLevel:
		if !containsString(role.GrantedSpacePermissions, "TeamCreate") && !containsString(role.GrantedSpacePermissions, "TeamEdit") {
			return false
		}
		if len(roleSpaces) == 0 {
			return true
		}
		for spaceID := range roleSpaces {
			if _, ok := adminSpaces[spaceID]; ok {
				return true
			}
		}
	}
	return false
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func uniqueSortedStrings(values []string) []string {
	unique := make(map[string]struct{}, len(values))
	for _, value := range values {
		unique[value] = struct{}{}
	}
	result := make([]string, 0, len(unique))
	for value := range unique {
		result = append(result, value)
	}
	sort.Slice(result, func(i, j int) bool {
		return strings.ToLower(result[i]) < strings.ToLower(result[j])
	})
	return result
}

func formatAdminServiceAccount(finding adminServiceAccountFinding, includeAgentLabel bool) string {
	var line strings.Builder
	line.WriteString(finding.user.Username)
	if includeAgentLabel && finding.user.ServiceAccountType == "Agent" {
		line.WriteString(" (AI agent)")
	}
	if !finding.user.IsActive {
		line.WriteString(" (inactive)")
	}
	line.WriteString(" - ")
	switch finding.level {
	case adminSystemAdministrator:
		line.WriteString("System administrator")
	case adminSystemManager:
		line.WriteString("System manager-level")
	case adminSpaceLevel:
		line.WriteString("Space admin in ")
		line.WriteString(strings.Join(finding.spaces, ", "))
	}
	if len(finding.teams) == 0 {
		line.WriteString(" (teams: none identified)")
	} else {
		line.WriteString(" (teams: ")
		line.WriteString(strings.Join(finding.teams, ", "))
		line.WriteByte(')')
	}
	return line.String()
}
