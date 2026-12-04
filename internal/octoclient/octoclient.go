// Package octoclient creates Octopus API clients that obey Octopus Server's rate limits.
//
// Octopus Server 2026.3 and later can reject requests with 429 Too Many Requests. These clients pace their
// requests using the server's rate limit headers and retry rejected requests, so a large audit (or test) is
// slowed down rather than failed. See https://octopus.com/docs/administration/managing-infrastructure/rate-limiting
package octoclient

import (
	"net/http"
	"net/url"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/client"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/client/ratelimit"
)

// NewRateLimitedHttpClient returns an HTTP client that obeys Octopus Server's rate limits.
// A nil base uses http.DefaultTransport.
func NewRateLimitedHttpClient(base http.RoundTripper) *http.Client {
	return &http.Client{Transport: ratelimit.NewTransport(base, ratelimit.DefaultOptions())}
}

// CreateClient returns a rate-limited Octopus client that authenticates with an API key. It has the same
// signature as the test framework's octoclient.CreateClient, so tests can use it as a drop-in replacement.
func CreateClient(uri string, spaceId string, apiKey string) (*client.Client, error) {
	apiURL, err := url.Parse(uri)
	if err != nil {
		return nil, err
	}

	return client.NewClient(NewRateLimitedHttpClient(nil), apiURL, apiKey, spaceId)
}
