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
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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
	perpetualCheck = "OctoLintPerpetualApiKeys"
	agentCheck     = "OctoLintFullAccessAgentKeys"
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
	// Arrange: one key that never expires and one that does.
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

	perpetualKey, err := octopusClient.APIKeys.Create(&users.CreateAPIKey{
		Purpose: "octolint skill test - perpetual",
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

	// Assert. The server is shared, so only assert on the keys this test created, plus the
	// server's admin key.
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

	foundPerpetual := false
	for _, f := range perpetual.Findings {
		switch purposeOf(f) {
		case "octolint skill test - perpetual":
			foundPerpetual = true
		case "octolint skill test - expiring":
			return errors.New(perpetualCheck + " flagged a key that expires")
		}
	}
	if !foundPerpetual {
		// Report what the server stored and what the script saw (purposes and expiry dates only, no keys).
		stored := "none"
		if perpetualKey.Expires != nil {
			stored = perpetualKey.Expires.String()
		}
		seen := []string{}
		for _, f := range perpetual.Findings {
			expiry := "none"
			if f.Expires != nil {
				expiry = *f.Expires
			}
			seen = append(seen, fmt.Sprintf("%q (user %s, expires %s)", purposeOf(f), f.Username, expiry))
		}
		return fmt.Errorf("%s did not flag the key created without an expiry. The server stored its expiry as %s. "+
			"The script flagged: %s", perpetualCheck, stored, strings.Join(seen, "; "))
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
	for _, secret := range []string{perpetualKey.APIKey, expiringKey.APIKey, test.ApiKey} {
		if secret != "" && (strings.Contains(jsonOut, secret) || strings.Contains(textOut, secret)) {
			return errors.New("the script printed a full API key")
		}
	}

	return nil
}
