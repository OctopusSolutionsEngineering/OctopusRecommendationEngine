package octoclient

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// TestRateLimitedHttpClientRetries429 checks that a request rejected by Octopus Server's rate limiter
// is sent again after the Retry-After delay, instead of failing the check.
func TestRateLimitedHttpClientRetries429(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	res, err := NewRateLimitedHttpClient(nil).Get(server.URL + "/api")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 after a retry, got %d", res.StatusCode)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 requests, got %d", calls.Load())
	}
}
