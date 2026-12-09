//go:build skill

// Package skill holds integration tests for the octolint Claude skill's bundled scripts. They run against a
// temporary Octopus server started by the same test framework as the Go checks' tests (SQL Server and Octopus
// containers), so they need Docker and the LICENSE environment variable.
//
// Starting Octopus takes minutes, so all tests in the package share one server, started once in TestMain, and
// run in parallel. Tests must therefore create the data they need and only assert on that data, never on the
// server being otherwise empty.
//
// The build tag keeps these tests out of the Go binary's test run. Run them with:
//
//	go test -tags skill ./test/skill/...
//
// SKILLTESTPYTHON names the Python interpreter (default python3).
package skill

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/users"
	"github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/internal/octoclient"
	"github.com/OctopusSolutionsEngineering/OctopusTerraformTestFramework/v2/test"
)

const (
	perpetualCheck    = "OctoLintPerpetualApiKeys"
	agentCheck        = "OctoLintFullAccessAgentKeys"
	failedLoginsCheck = "OctoLintFailedLogins"
)

// octopus is the server shared by every test in the package.
var octopus *test.OctopusContainer

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		os.Exit(0)
	}

	framework := test.OctopusContainerTest{}
	container, _, sqlServer, network, err := framework.ArrangeContainer()
	if err != nil {
		fmt.Println("Failed to start the Octopus test server: " + err.Error())
		os.Exit(1)
	}
	octopus = container

	code := m.Run()

	_ = framework.CleanUp(context.Background(), container, sqlServer, network)
	os.Exit(code)
}

type apiKeyFinding struct {
	Key      string  `json:"key"`
	Username string  `json:"username"`
	Purpose  *string `json:"purpose"`
	Expires  *string `json:"expires"`
}

type apiKeyChecksResult struct {
	UsersScanned int      `json:"usersScanned"`
	UsersSkipped []string `json:"usersSkipped"`
	Checks       []struct {
		Check    string          `json:"check"`
		Result   string          `json:"result"`
		Findings []apiKeyFinding `json:"findings"`
	} `json:"checks"`
}

func scriptPath(name string) string {
	return filepath.Join("..", "..", ".claude", "skills", "octolint", "scripts", name)
}

func python() string {
	if p := os.Getenv("SKILLTESTPYTHON"); p != "" {
		return p
	}
	return "python3"
}

// runScript runs a skill script the way the skill does: credentials in the environment, never in arguments.
func runScript(serverUrl string, args ...string) (string, error) {
	cmd := exec.Command(python(), append([]string{"-I", scriptPath("api_key_checks.py"), "--url", serverUrl}, args...)...)
	cmd.Env = append(os.Environ(), "OCTOPUS_API_KEY="+test.ApiKey)
	out, err := cmd.Output()
	if err != nil {
		return string(out), fmt.Errorf("api_key_checks.py failed: %w\n%s", err, out)
	}
	return string(out), nil
}

func purposeOf(f apiKeyFinding) string {
	if f.Purpose == nil {
		return ""
	}
	return *f.Purpose
}

func TestApiKeyChecksScript(t *testing.T) {
	t.Parallel()
	if err := apiKeyChecksScript(octopus); err != nil {
		t.Fatal(err)
	}
}

func apiKeyChecksScript(container *test.OctopusContainer) error {
	// Arrange: a key requested without an expiry and one with an expiry. Current Octopus servers give a key
	// requested without an expiry a default one, so the test doesn't assume the first key is perpetual: it
	// compares the script's findings with the keys the server actually stored. The test framework's admin
	// key never expires, so there is always at least one perpetual key.
	octopusClient, err := octoclient.CreateClient(container.URI, "", test.ApiKey)
	if err != nil {
		return err
	}

	allUsers, err := octopusClient.Users.GetAll()
	if err != nil {
		return err
	}
	if len(allUsers) == 0 {
		return errors.New("the server has no users")
	}

	noExpiryKey, err := octopusClient.APIKeys.Create(&users.CreateAPIKey{
		Purpose: "octolint skill test - no expiry requested",
		UserID:  allUsers[0].ID,
	})
	if err != nil {
		return err
	}

	// Whole seconds: Octopus rejects Go's nanosecond timestamps.
	expires := time.Now().UTC().Add(30 * 24 * time.Hour).Truncate(time.Second)
	expiringKey, err := octopusClient.APIKeys.Create(&users.CreateAPIKey{
		Purpose: "octolint skill test - expiring",
		UserID:  allUsers[0].ID,
		Expires: &expires,
	})
	if err != nil {
		return err
	}

	// Act
	jsonOut, err := runScript(container.URI, "--json")
	if err != nil {
		return err
	}
	textOut, err := runScript(container.URI)
	if err != nil {
		return err
	}

	// Expected: every stored key that never expires, except the guest user's, as "username/purpose".
	expected := map[string]int{}
	for _, user := range allUsers {
		if user.Username == "guest" {
			continue
		}
		keys, err := octopusClient.APIKeys.GetByUserID(user.ID)
		if err != nil {
			return err
		}
		for _, key := range keys {
			if key.Expires == nil {
				expected[user.Username+"/"+key.Purpose]++
			}
		}
	}
	if len(expected) == 0 {
		return errors.New("the server has no perpetual API keys, but the test framework's admin key should be one")
	}

	// Assert. The server is shared, so findings may include keys other tests create; every expected key must
	// be flagged, and every flagged key must never expire.
	result := apiKeyChecksResult{}
	if err := json.Unmarshal([]byte(jsonOut), &result); err != nil {
		return fmt.Errorf("the script's JSON output did not parse: %w\n%s", err, jsonOut)
	}

	if result.UsersScanned < len(allUsers) {
		return fmt.Errorf("the script scanned %d users, expected at least %d", result.UsersScanned, len(allUsers))
	}
	if len(result.UsersSkipped) != 0 {
		return fmt.Errorf("the script skipped users with an admin key: %v", result.UsersSkipped)
	}

	checks := map[string]int{}
	for i, c := range result.Checks {
		checks[c.Check] = i
	}

	perpetualIndex, ok := checks[perpetualCheck]
	if !ok {
		return errors.New(perpetualCheck + " did not run")
	}
	perpetual := result.Checks[perpetualIndex]
	if perpetual.Result != "Warning" {
		return fmt.Errorf("%s returned %s, expected Warning", perpetualCheck, perpetual.Result)
	}

	flagged := map[string]int{}
	for _, f := range perpetual.Findings {
		if f.Expires != nil {
			return fmt.Errorf("%s flagged a key that expires on %s", perpetualCheck, *f.Expires)
		}
		if purposeOf(f) == expiringKey.Purpose {
			return errors.New(perpetualCheck + " flagged the key created with an expiry")
		}
		flagged[f.Username+"/"+purposeOf(f)]++
	}
	for key, count := range expected {
		if flagged[key] < count {
			return fmt.Errorf("%s did not flag the perpetual key %q (flagged %d of %d)", perpetualCheck, key,
				flagged[key], count)
		}
	}
	if noExpiryKey.Expires != nil && flagged[allUsers[0].Username+"/"+noExpiryKey.Purpose] > 0 {
		return fmt.Errorf("%s flagged the key the server gave a default expiry (%s)", perpetualCheck,
			noExpiryKey.Expires.UTC().Format(time.RFC3339))
	}

	agentIndex, ok := checks[agentCheck]
	if !ok {
		return errors.New(agentCheck + " did not run")
	}
	for _, f := range result.Checks[agentIndex].Findings {
		if strings.HasPrefix(purposeOf(f), "octolint skill test - ") {
			return errors.New(agentCheck + " flagged a key that isn't an AI agent key")
		}
	}

	if !strings.HasPrefix(textOut, "["+perpetualCheck+"] The following API keys do not expire:") {
		return fmt.Errorf("unexpected text output:\n%s", textOut)
	}

	// Never print secrets: neither the new keys nor the key the script authenticated with.
	for _, secret := range []string{noExpiryKey.APIKey, expiringKey.APIKey, test.ApiKey} {
		if secret != "" && (strings.Contains(jsonOut, secret) || strings.Contains(textOut, secret)) {
			return errors.New("the script printed a full API key")
		}
	}

	return nil
}

type failedLoginFinding struct {
	Category    string  `json:"category"`
	Identity    string  `json:"identity"`
	Kind        string  `json:"kind"`
	Attempts    int     `json:"attempts"`
	MatchedUser *string `json:"matchedUser"`
	ApiKey      *struct {
		Source string `json:"source"`
		Owners []struct {
			Key      string  `json:"key"`
			Username string  `json:"username"`
			Purpose  *string `json:"purpose"`
			Status   string  `json:"status"`
		} `json:"owners"`
	} `json:"apiKey"`
}

type failedLoginsResult struct {
	Checks []struct {
		Check      string               `json:"check"`
		Result     string               `json:"result"`
		Days       int                  `json:"days"`
		EventsRead int                  `json:"eventsRead"`
		Findings   []failedLoginFinding `json:"findings"`
	} `json:"checks"`
}

// failLogin sends a username and password login that Octopus refuses, which it records as a LoginFailed event.
func failLogin(serverUrl string, username string) error {
	body, err := json.Marshal(map[string]any{"Username": username, "Password": "not-the-password", "RememberMe": false})
	if err != nil {
		return err
	}
	response, err := http.Post(serverUrl+"/api/users/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 400 {
		return fmt.Errorf("a login with the wrong password returned HTTP %d", response.StatusCode)
	}
	return nil
}

func TestFailedLoginsCheck(t *testing.T) {
	t.Parallel()
	if err := failedLogins(t, octopus); err != nil {
		t.Fatal(err)
	}
}

func failedLogins(t *testing.T, container *test.OctopusContainer) error {
	octopusClient, err := octoclient.CreateClient(container.URI, "", test.ApiKey)
	if err != nil {
		return err
	}

	// Arrange: a person's account, and an API key of theirs that someone pastes into the login form.
	allUsers, err := octopusClient.Users.GetAll()
	if err != nil {
		return err
	}
	var person *users.User
	for _, user := range allUsers {
		if !user.IsService && user.Username != "guest" {
			person = user
			break
		}
	}
	if person == nil {
		return errors.New("the server has no user who isn't a service account or guest")
	}

	expires := time.Now().UTC().Add(30 * 24 * time.Hour).Truncate(time.Second)
	pastedKey, err := octopusClient.APIKeys.Create(&users.CreateAPIKey{
		Purpose: "octolint skill test - pasted into login",
		UserID:  person.ID,
		Expires: &expires,
	})
	if err != nil {
		return err
	}
	if pastedKey.APIKey == "" {
		return errors.New("the server didn't return the new API key")
	}

	// Act: one failed login per case, so the server's brute-force protection isn't triggered.
	if err := failLogin(container.URI, person.Username); err != nil {
		return err
	}
	if err := failLogin(container.URI, pastedKey.APIKey); err != nil {
		return err
	}

	// A request with an API key Octopus doesn't know, in the header. Octopus records it as a failed login, with the
	// key masked to its first 8 characters. Built at runtime, so the source holds nothing that looks like a key to
	// secret scanners.
	unknownKey := "API-" + strings.Repeat("Z", 24) + "OCTOLINT"
	request, err := http.NewRequest(http.MethodGet, container.URI+"/api/users/me", nil)
	if err != nil {
		return err
	}
	request.Header.Set("X-Octopus-ApiKey", unknownKey)
	if response, err := http.DefaultClient.Do(request); err == nil {
		_ = response.Body.Close()
	}

	jsonOut, err := runScript(container.URI, "--checks", failedLoginsCheck, "--json")
	if err != nil {
		return err
	}
	textOut, err := runScript(container.URI, "--checks", failedLoginsCheck, "--days", "7")
	if err != nil {
		return err
	}
	// Shows in the test log what this Octopus version records, which helps when its event messages change.
	t.Log(textOut)

	// Assert
	result := failedLoginsResult{}
	if err := json.Unmarshal([]byte(jsonOut), &result); err != nil {
		return fmt.Errorf("the script's JSON output did not parse: %w\n%s", err, jsonOut)
	}
	if len(result.Checks) != 1 || result.Checks[0].Check != failedLoginsCheck {
		return fmt.Errorf("expected only %s to run:\n%s", failedLoginsCheck, jsonOut)
	}
	check := result.Checks[0]
	if check.Result != "Warning" || check.Days != 30 {
		return fmt.Errorf("%s returned %s over %d days, expected Warning over 30", failedLoginsCheck, check.Result,
			check.Days)
	}

	var passwordFinding, keyFinding, unknownKeyFinding *failedLoginFinding
	for i, f := range check.Findings {
		if f.Category != "LoginFailed" {
			continue
		}
		if f.Kind == "apiKey" && f.Identity == unknownKey[:8]+"..." {
			unknownKeyFinding = &check.Findings[i]
		}
		if f.Kind == "username" && strings.EqualFold(f.Identity, person.Username) {
			passwordFinding = &check.Findings[i]
		}
		if f.Kind == "apiKey" && f.ApiKey != nil {
			for _, owner := range f.ApiKey.Owners {
				if owner.Purpose != nil && *owner.Purpose == pastedKey.Purpose {
					keyFinding = &check.Findings[i]
				}
			}
		}
	}

	if passwordFinding == nil {
		return fmt.Errorf("%s did not report the failed login for %s:\n%s", failedLoginsCheck, person.Username, jsonOut)
	}
	if passwordFinding.MatchedUser == nil || *passwordFinding.MatchedUser != person.Username {
		return fmt.Errorf("%s did not match the failed login to user %s:\n%s", failedLoginsCheck, person.Username,
			jsonOut)
	}

	if keyFinding == nil {
		return fmt.Errorf("%s did not attribute the pasted API key to %s:\n%s", failedLoginsCheck, person.Username,
			jsonOut)
	}
	if len(keyFinding.ApiKey.Owners) != 1 {
		return fmt.Errorf("the pasted key's hint matched %d keys, expected 1:\n%s", len(keyFinding.ApiKey.Owners),
			jsonOut)
	}
	owner := keyFinding.ApiKey.Owners[0]
	if owner.Username != person.Username || owner.Status != "valid" || keyFinding.ApiKey.Source != "message" {
		return fmt.Errorf("the pasted key was attributed to %s (%s, from the %s), expected %s (valid, from the message)",
			owner.Username, owner.Status, keyFinding.ApiKey.Source, person.Username)
	}

	if unknownKeyFinding == nil {
		return fmt.Errorf("%s did not report the request with an unknown API key as a key attempt:\n%s",
			failedLoginsCheck, jsonOut)
	}
	if len(unknownKeyFinding.ApiKey.Owners) != 0 {
		return fmt.Errorf("%s attributed an unknown API key to %d keys, expected none:\n%s", failedLoginsCheck,
			len(unknownKeyFinding.ApiKey.Owners), jsonOut)
	}

	if !strings.HasPrefix(textOut, "["+failedLoginsCheck+"] The following logins failed in the last 7 days:") {
		return fmt.Errorf("unexpected text output:\n%s", textOut)
	}

	// Never print secrets: not the pasted key, the unknown key, or the key the script authenticated with.
	for _, secret := range []string{pastedKey.APIKey, unknownKey, test.ApiKey} {
		if strings.Contains(jsonOut, secret) || strings.Contains(textOut, secret) {
			return errors.New("the script printed a full API key")
		}
	}

	return nil
}
