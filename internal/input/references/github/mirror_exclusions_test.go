package github

import (
	"net/http"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references"
)

func TestPolicyExcludesWorkflowRepositoryFromMirrors(t *testing.T) {
	t.Parallel()
	const path = "/.github/workflows/build.yml"
	const source = "on: workflow_call\njobs: {}\n"
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.Path {
		case "raw.githubusercontent.com/example/workflows/" + sha + path:
			return respond(r, http.StatusServiceUnavailable, "", ""), nil
		case "api.github.com/repos/example/workflows":
			return respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/workflows"}`), nil
		case "api.github.com/repos/example/workflows/git/commits/" + sha:
			return respond(r, http.StatusOK, "", `{"sha":"`+sha+`"}`), nil
		case "api.github.com/repos/example/workflows/contents" + path:
			return respond(r, http.StatusOK, "", source), nil
		}
		t.Fatalf("unexpected request %s", r.URL)
		return nil, nil
	}}
	client, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	provider := client.WithWorkflowMetadataMirrors(references.AllowUnknownMirrors, []string{"github.com/example/*"})
	result, err := provider.LookupWorkflow(t.Context(), "example/workflows"+path+"@"+sha)
	if err != nil || !result.Available() || result.Content() != source {
		t.Fatalf("lookup = %+v, %v", result, err)
	}
	if hosts.count("cdn.jsdelivr.net") != 0 || hosts.count("api.github.com") != 4 {
		t.Fatalf("requests = %v, want zero CDN and four REST requests", hosts.recorded())
	}
}
