package github

import (
	"net/http"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
)

func TestRequestAccountingLabelsJSDelivr(t *testing.T) {
	t.Parallel()
	ctx, tracker := accounting.TrackRequests(t.Context())
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "raw.githubusercontent.com":
			return respond(r, http.StatusServiceUnavailable, "", ""), nil
		case "cdn.jsdelivr.net":
			if r.Header.Get("Authorization") != "" {
				t.Fatalf("credentials sent to jsDelivr: %s", r.URL)
			}
			return respond(r, http.StatusOK, jsDelivrYAML, "on: workflow_call\njobs: {}\n"), nil
		}
		t.Fatalf("unexpected request %s", r.URL)
		return nil, nil
	}}
	client, err := New(Options{Mirrors: references.AllowUnknownMirrors, Token: "fixture-token", Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Lookup(ctx, ref(t, "example/action@"+sha)); err != nil || hosts.count("cdn.jsdelivr.net") != 1 {
		t.Fatalf("manifest error=%v requests=%v", err, hosts.recorded())
	}
	if workflow, err := client.LookupWorkflow(ctx, "example/action/.github/workflows/build.yml@"+sha); err != nil || !workflow.Available() {
		t.Fatalf("workflow=%+v,%v", workflow, err)
	}
	type group struct {
		host        string
		credentials accounting.CredentialStatus
		kind        accounting.RequestKind
		purpose     string
		attempts    uint64
		failures    uint64
	}
	var groups []group
	for _, counts := range tracker.Statistics().Requests {
		if counts.Priority != accounting.Enrichment {
			t.Fatalf("group=%+v", counts)
		}
		groups = append(groups, group{counts.Host, counts.Credentials, counts.RequestKind, counts.Purpose, counts.Attempts, counts.Failures})
	}
	want := []group{
		{"cdn.jsdelivr.net", accounting.NoCredentials, accounting.HTTP, "action-metadata", 1, 0},
		{"cdn.jsdelivr.net", accounting.NoCredentials, accounting.HTTP, "workflow-metadata", 1, 0},
		{"raw.githubusercontent.com", accounting.CredentialsProvided, accounting.HTTP, "action-metadata", 1, 1},
		{"raw.githubusercontent.com", accounting.CredentialsProvided, accounting.HTTP, "workflow-metadata", 1, 1},
	}
	if !slices.Equal(groups, want) {
		t.Fatalf("groups=%+v, want %+v", groups, want)
	}
}
