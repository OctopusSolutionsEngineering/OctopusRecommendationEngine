package security

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/client"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/newclient"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/resources"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/checks"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/config"
	"go.uber.org/zap"
)

const (
	OctoLintFullAccessAgentKeys = "OctoLintFullAccessAgentKeys"
	OctoLintFailedLogins        = "OctoLintFailedLogins"
	securityPageSize            = 1000
)

type securityUser struct {
	ID                 string `json:"Id"`
	Username           string `json:"Username"`
	EmailAddress       string `json:"EmailAddress"`
	IsActive           bool   `json:"IsActive"`
	IsService          bool   `json:"IsService"`
	IsServiceAccount   bool   `json:"IsServiceAccount"`
	ServiceAccountType string `json:"ServiceAccountType"`
}

type securityAPIKey struct {
	ID     string `json:"Id"`
	ApiKey struct {
		Hint string `json:"Hint"`
	} `json:"ApiKey"`
	ActorType   string     `json:"ActorType"`
	AccessLevel string     `json:"AccessLevel"`
	Purpose     string     `json:"Purpose"`
	Expires     *time.Time `json:"Expires"`
}

type securityEvent struct {
	Category   string    `json:"Category"`
	Message    string    `json:"Message"`
	Occurred   time.Time `json:"Occurred"`
	IpAddress  string    `json:"IpAddress"`
	Username   string    `json:"Username"`
	UserID     string    `json:"UserId"`
	ApiKeyID   string    `json:"ApiKeyId"`
	ApiKeyHint string    `json:"ApiKeyHint"`
}

func getSecurityPages[T any](octopusClient *client.Client, path string) ([]T, error) {
	var items []T
	for path != "" {
		page, err := newclient.Get[resources.Resources[T]](octopusClient.HttpSession(), path)
		if err != nil {
			return nil, err
		}
		items = append(items, page.Items...)
		path = page.Links.PageNext
	}
	return items, nil
}

func securityQueryPath(path string, query url.Values) string {
	encoded := query.Encode()
	if encoded == "" {
		return path
	}
	return path + "?" + encoded
}

func getSecurityUsers(octopusClient *client.Client) ([]securityUser, error) {
	query := url.Values{"skip": {"0"}, "take": {fmt.Sprint(securityPageSize)}}
	return getSecurityPages[securityUser](octopusClient, securityQueryPath("/api/users", query))
}

func getSecurityUserAPIKeys(octopusClient *client.Client, userID string) ([]securityAPIKey, error) {
	query := url.Values{"skip": {"0"}, "take": {fmt.Sprint(securityPageSize)}}
	path := "/api/users/" + url.PathEscape(userID) + "/apikeys"
	return getSecurityPages[securityAPIKey](octopusClient, securityQueryPath(path, query))
}

func securityAPIKeyLabel(key securityAPIKey) string {
	if key.ApiKey.Hint != "" {
		return key.ApiKey.Hint + "..."
	}
	if key.ID != "" {
		return key.ID
	}
	return "unknown key"
}

type OctopusFullAccessAgentKeysCheck struct {
	client       *client.Client
	errorHandler checks.OctopusClientErrorHandler
}

func NewOctopusFullAccessAgentKeysCheck(octopusClient *client.Client, _ *config.OctolintConfig, errorHandler checks.OctopusClientErrorHandler) OctopusFullAccessAgentKeysCheck {
	return OctopusFullAccessAgentKeysCheck{client: octopusClient, errorHandler: errorHandler}
}

func (o OctopusFullAccessAgentKeysCheck) Id() string {
	return OctoLintFullAccessAgentKeys
}

func (o OctopusFullAccessAgentKeysCheck) Execute(_ int) (checks.OctopusCheckResult, error) {
	if o.client == nil {
		return nil, errors.New("octoclient is nil")
	}

	zap.L().Debug("Starting check " + o.Id())
	defer zap.L().Debug("Ended check " + o.Id())

	users, err := getSecurityUsers(o.client)
	if err != nil {
		return o.errorHandler.HandleError(o.Id(), checks.Security, err)
	}

	findings := make([]string, 0)
	for _, user := range users {
		keys, err := getSecurityUserAPIKeys(o.client, user.ID)
		if err != nil {
			if !o.errorHandler.ShouldContinue(err) {
				return nil, err
			}
			continue
		}

		for _, key := range keys {
			if key.ActorType != "AiAgent" || key.AccessLevel != "FullAccess" {
				continue
			}
			expires := "never expires"
			if key.Expires != nil {
				expires = "expires " + key.Expires.Format("2006-01-02")
			}
			purpose := key.Purpose
			if purpose == "" {
				purpose = "none"
			}
			findings = append(findings, fmt.Sprintf("%s (%s, purpose: %s, %s)", securityAPIKeyLabel(key), user.Username, purpose, expires))
		}
	}

	sort.Strings(findings)
	if len(findings) > 0 {
		return checks.NewOctopusCheckResultImpl(
			"The following AI agent API keys have full access. Consider issuing agent keys with a narrower access level:\n"+strings.Join(findings, "\n"),
			o.Id(),
			"",
			checks.Warning,
			checks.Security), nil
	}
	return checks.NewOctopusCheckResultImpl(
		"No AI agent API keys with full access found",
		o.Id(),
		"",
		checks.Ok,
		checks.Security), nil
}

var (
	loginFailedMessage = regexp.MustCompile(`(?s)^Login failed for (?P<identity>.*) from (?P<ip>\S+)$`)
	loginAPIKey        = regexp.MustCompile(`(?i)^(?P<visible>API-[A-Z0-9]{4,})(?P<mask>[•*.…]*)$`)
	apiKeyInText       = regexp.MustCompile(`(?i)API-[A-Z0-9]{8,}`)
	unexpandedValue    = regexp.MustCompile(`^(\$\{[^}]*\}|\$\([^)]*\)|\$[A-Za-z_][A-Za-z0-9_]*|#\{[^}]*\}|%[^%\s]+%|\{\{.*\}\})$`)
	credentialName     = regexp.MustCompile(`(?i)api.?key|token|secret|password`)
)

const (
	shownAPIKeyCharacters = 8
	fullAPIKeyCharacters  = 24
)

type loginKeyOwner struct {
	username string
	purpose  string
	status   string
}

type loginAPIKeyMatch struct {
	owners       []loginKeyOwner
	fullKeyInLog bool
}

type failedLogin struct {
	category    string
	identity    string
	ipAddress   string
	kind        string
	attempts    int
	last        time.Time
	matchedUser string
	apiKey      loginAPIKeyMatch
	note        string
}

type failedLoginKey struct {
	category string
	kind     string
	identity string
	ip       string
}

func (o OctopusFailedLoginsCheck) Id() string {
	return OctoLintFailedLogins
}

type OctopusFailedLoginsCheck struct {
	client       *client.Client
	config       *config.OctolintConfig
	errorHandler checks.OctopusClientErrorHandler
}

func NewOctopusFailedLoginsCheck(octopusClient *client.Client, cfg *config.OctolintConfig, errorHandler checks.OctopusClientErrorHandler) OctopusFailedLoginsCheck {
	return OctopusFailedLoginsCheck{client: octopusClient, config: cfg, errorHandler: errorHandler}
}

func (o OctopusFailedLoginsCheck) Execute(_ int) (checks.OctopusCheckResult, error) {
	if o.client == nil {
		return nil, errors.New("octoclient is nil")
	}

	if o.config == nil {
		return nil, errors.New("octolint config is nil")
	}
	days := o.config.FailedLoginDays
	if days < 1 {
		return o.errorHandler.HandleError(o.Id(), checks.Security, fmt.Errorf("failedLoginDays must be 1 or more, not %d", days))
	}

	zap.L().Debug("Starting check " + o.Id())
	defer zap.L().Debug("Ended check " + o.Id())

	users, err := getSecurityUsers(o.client)
	if err != nil {
		return o.errorHandler.HandleError(o.Id(), checks.Security, err)
	}

	since := time.Now().UTC().AddDate(0, 0, -days)
	query := url.Values{
		"eventCategories": {"LoginFailed,LoginBanned,IpAddressBanned"},
		"from":            {since.Format(time.RFC3339)},
		"skip":            {"0"},
		"take":            {fmt.Sprint(securityPageSize)},
	}
	events, err := getSecurityPages[securityEvent](o.client, securityQueryPath("/api/events", query))
	if err != nil {
		return o.errorHandler.HandleError(o.Id(), checks.Security, err)
	}

	var cachedKeys []securityUserKey
	keysLoaded := false
	getKeys := func() ([]securityUserKey, error) {
		if keysLoaded {
			return cachedKeys, nil
		}
		keysLoaded = true
		for _, user := range users {
			keys, keyErr := getSecurityUserAPIKeys(o.client, user.ID)
			if keyErr != nil {
				if !o.errorHandler.ShouldContinue(keyErr) {
					return nil, keyErr
				}
				continue
			}
			for _, key := range keys {
				cachedKeys = append(cachedKeys, securityUserKey{user: user, key: key})
			}
		}
		return cachedKeys, nil
	}

	grouped := make(map[failedLoginKey]*failedLogin)
	now := time.Now().UTC()
	for _, event := range events {
		if !event.Occurred.IsZero() && event.Occurred.Before(since) {
			continue
		}
		var keys []securityUserKey
		if failedLoginNeedsAPIKeys(event) {
			keys, err = getKeys()
			if err != nil {
				return o.errorHandler.HandleError(o.Id(), checks.Security, err)
			}
		}
		entry := classifyFailedLogin(event, users, keys, now)
		groupKey := failedLoginKey{
			category: event.Category,
			kind:     entry.kind,
			identity: strings.ToLower(entry.identity),
			ip:       entry.ipAddress,
		}
		group := grouped[groupKey]
		if group == nil {
			group = &entry
			grouped[groupKey] = group
		}
		group.attempts++
		if event.Occurred.After(group.last) {
			group.last = event.Occurred
		}
	}

	findings := make([]failedLogin, 0, len(grouped))
	for _, finding := range grouped {
		findings = append(findings, *finding)
	}
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].attempts != findings[j].attempts {
			return findings[i].attempts > findings[j].attempts
		}
		return findings[i].last.After(findings[j].last)
	})

	if len(findings) == 0 {
		return checks.NewOctopusCheckResultImpl(
			fmt.Sprintf("No failed logins in the last %d days", days),
			o.Id(),
			"",
			checks.Ok,
			checks.Security), nil
	}

	lines := make([]string, 0, len(findings))
	for _, finding := range findings {
		lines = append(lines, describeFailedLogin(finding))
	}
	return checks.NewOctopusCheckResultImpl(
		fmt.Sprintf("The following logins failed in the last %d days:\n%s", days, strings.Join(lines, "\n")),
		o.Id(),
		"",
		checks.Warning,
		checks.Security), nil
}

type securityUserKey struct {
	user securityUser
	key  securityAPIKey
}

func classifyFailedLogin(event securityEvent, users []securityUser, keys []securityUserKey, now time.Time) failedLogin {
	message := event.Message
	ip := event.IpAddress
	var match []string
	if event.Category == "LoginFailed" {
		match = loginFailedMessage.FindStringSubmatch(message)
	}
	identity := ""
	if match != nil {
		identity = strings.TrimSpace(match[1])
		if ip == "" {
			ip = match[2]
		}
	}

	if event.ApiKeyID != "" || event.ApiKeyHint != "" {
		shown := event.ApiKeyID
		if event.ApiKeyHint != "" {
			shown = redactAPIKey(event.ApiKeyHint)
		}
		owners := make([]loginKeyOwner, 0)
		for _, candidate := range keys {
			if (event.ApiKeyID != "" && candidate.key.ID == event.ApiKeyID) ||
				(event.ApiKeyHint != "" && candidate.key.ApiKey.Hint != "" &&
					strings.HasPrefix(strings.ToUpper(event.ApiKeyHint), strings.ToUpper(candidate.key.ApiKey.Hint))) {
				owners = append(owners, loginKeyOwnerFor(candidate, now))
			}
		}
		if len(owners) == 0 && event.Username != "" && event.UserID != "users-system" {
			owners = append(owners, loginKeyOwner{username: event.Username, status: "unknown"})
		}
		return failedLogin{
			category:  event.Category,
			identity:  shown,
			ipAddress: ip,
			kind:      "apiKey",
			apiKey:    loginAPIKeyMatch{owners: owners},
		}
	}

	if event.UserID != "" && event.UserID != "users-system" && event.Username != "" && identity == "" {
		return failedLogin{category: event.Category, identity: event.Username, ipAddress: ip, kind: "user", matchedUser: event.Username}
	}

	if match == nil {
		return failedLogin{category: event.Category, identity: redactAPIKey(message), kind: "other"}
	}

	if keyMatch := loginAPIKey.FindStringSubmatch(identity); keyMatch != nil {
		visible := strings.ToUpper(keyMatch[1])
		owners := make([]loginKeyOwner, 0)
		for _, candidate := range keys {
			hint := strings.ToUpper(candidate.key.ApiKey.Hint)
			if hint != "" && (strings.HasPrefix(visible, hint) || strings.HasPrefix(hint, visible)) {
				owners = append(owners, loginKeyOwnerFor(candidate, now))
			}
		}
		shown := visible[:min(shownAPIKeyCharacters, len(visible))] + "..."
		if len(owners) == 1 {
			for _, candidate := range keys {
				if candidate.user.Username == owners[0].username && strings.HasPrefix(visible, strings.ToUpper(candidate.key.ApiKey.Hint)) {
					shown = candidate.key.ApiKey.Hint + "..."
					break
				}
			}
		}
		return failedLogin{
			category:  event.Category,
			identity:  shown,
			ipAddress: ip,
			kind:      "apiKey",
			apiKey: loginAPIKeyMatch{
				owners:       owners,
				fullKeyInLog: keyMatch[2] == "" && len(visible) >= fullAPIKeyCharacters,
			},
		}
	}

	if unexpandedValue.MatchString(identity) {
		note := "an unexpanded variable: a script sent its placeholder instead of the value"
		if credentialName.MatchString(identity) {
			note += ", probably meant to be an API key"
		}
		return failedLogin{category: event.Category, identity: identity, ipAddress: ip, kind: "placeholder", note: note}
	}

	user, exact := findFailedLoginUser(users, identity)
	note := ""
	if !exact && user != "" {
		note = "probable"
	}
	return failedLogin{
		category:    event.Category,
		identity:    redactAPIKey(identity),
		ipAddress:   ip,
		kind:        "username",
		matchedUser: user,
		note:        note,
	}
}

func failedLoginNeedsAPIKeys(event securityEvent) bool {
	if event.ApiKeyID != "" || event.ApiKeyHint != "" {
		return true
	}
	if event.Category != "LoginFailed" {
		return false
	}
	match := loginFailedMessage.FindStringSubmatch(event.Message)
	return match != nil && loginAPIKey.MatchString(strings.TrimSpace(match[1]))
}

func loginKeyOwnerFor(candidate securityUserKey, now time.Time) loginKeyOwner {
	status := "valid"
	if candidate.key.Expires != nil && !candidate.key.Expires.After(now) {
		status = "expired"
	}
	return loginKeyOwner{username: candidate.user.Username, purpose: candidate.key.Purpose, status: status}
}

func findFailedLoginUser(users []securityUser, identity string) (string, bool) {
	wanted := strings.ToLower(strings.TrimSpace(identity))
	for _, user := range users {
		if wanted == strings.ToLower(user.Username) || wanted == strings.ToLower(user.EmailAddress) {
			return user.Username, true
		}
	}
	bare := bareLoginName(identity)
	if bare == "" {
		return "", false
	}
	matches := make(map[string]struct{})
	for _, user := range users {
		if bare == bareLoginName(user.Username) || bare == bareLoginName(user.EmailAddress) {
			matches[user.Username] = struct{}{}
		}
	}
	if len(matches) == 1 {
		for username := range matches {
			return username, false
		}
	}
	return "", false
}

func bareLoginName(name string) string {
	name = name[strings.LastIndex(name, "\\")+1:]
	name = strings.SplitN(name, "@", 2)[0]
	return strings.ToLower(strings.TrimSpace(name))
}

func redactAPIKey(value string) string {
	return apiKeyInText.ReplaceAllStringFunc(value, func(key string) string {
		return key[:min(shownAPIKeyCharacters, len(key))] + "..."
	})
}

func describeFailedLogin(failed failedLogin) string {
	identity := failed.identity
	if identity == "" {
		identity = "unknown"
	}
	prefix := ""
	if failed.category != "" && failed.category != "LoginFailed" {
		prefix = failed.category + ": "
	}
	last := "unknown"
	if !failed.last.IsZero() {
		last = failed.last.Format("2006-01-02")
	}
	if failed.kind == "other" {
		noun := "time"
		if failed.attempts != 1 {
			noun = "times"
		}
		return fmt.Sprintf("%s%s: %d %s, last %s", prefix, identity, failed.attempts, noun, last)
	}

	where := ""
	if failed.ipAddress != "" {
		where = " from " + failed.ipAddress
	}
	attempts := "attempt"
	if failed.attempts != 1 {
		attempts = "attempts"
	}
	detail := "no Octopus user has this username or email"
	switch failed.kind {
	case "apiKey":
		detail = describeFailedLoginKey(failed.apiKey)
	case "placeholder":
		detail = failed.note
	case "user":
		detail = "user " + failed.matchedUser
	case "username":
		if failed.matchedUser != "" {
			if failed.note == "probable" {
				detail = "probably user " + failed.matchedUser
			} else {
				detail = "user " + failed.matchedUser
			}
		}
	}
	return fmt.Sprintf("%s%s%s: %d %s, last %s (%s)", prefix, identity, where, failed.attempts, attempts, last, detail)
}

func describeFailedLoginKey(apiKey loginAPIKeyMatch) string {
	if len(apiKey.owners) == 0 {
		return "API key; no key on this server matches it (deleted, or from another server)"
	}
	if len(apiKey.owners) > 1 {
		owners := make([]string, 0, len(apiKey.owners))
		for _, owner := range apiKey.owners {
			purpose := owner.purpose
			if purpose == "" {
				purpose = "none"
			}
			owners = append(owners, fmt.Sprintf("%s (purpose: %s)", owner.username, purpose))
		}
		return "API key; its hint matches keys of " + strings.Join(owners, ", ")
	}

	owner := apiKey.owners[0]
	purpose := owner.purpose
	if purpose == "" {
		purpose = "none"
	}
	detail := fmt.Sprintf("API key of %s, purpose: %s", owner.username, purpose)
	switch owner.status {
	case "expired":
		detail += ", expired"
	case "valid":
		if apiKey.fullKeyInLog {
			detail += ", still valid. The audit log message holds the full key: revoke it"
		} else {
			detail += ", still valid"
		}
	}
	return detail
}
