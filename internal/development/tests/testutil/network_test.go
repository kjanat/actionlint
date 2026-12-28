package testutil

import (
	"net/http"
	"testing"
)

func TestMissingActionManifestOnlyInterceptsFixturePaths(t *testing.T) {
	t.Parallel()
	live := LiveGitHubAccessForTests{Transport: localHTTPTransport{base: http.DefaultTransport}}
	fixture := live.WithMissingActionManifest("example/action", "tag", "").
		WithMissingActionManifest("example/action", "commit", "nested/action")
	const raw = "https://raw.githubusercontent.com/example/action/"
	for _, tc := range []struct {
		url     string
		missing bool
	}{
		{raw + "tag/action.yml", true},
		{raw + "commit/nested/action/action.yaml", true},
		{raw + "commit/action.yml", false},
		{raw + "commit/nested/action/Dockerfile", false},
		{raw + "other/nested/action/action.yaml", false},
		{"https://github.com/example/action/tag/action.yml", false},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tc.url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := fixture.Transport.RoundTrip(req)
		if resp != nil {
			resp.Body.Close()
		}
		// The local transport rejects every request that reaches it.
		if tc.missing && (err != nil || resp.StatusCode != http.StatusNotFound) || !tc.missing && err == nil {
			t.Errorf("%s: got %v, %v, want fixture miss %t", tc.url, resp, err, tc.missing)
		}
	}
}
