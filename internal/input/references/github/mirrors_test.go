package github

import (
	"net/http"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references"
)

func TestRepositoryVisibilityComesFromGitHubResponses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, field string
		allowed     bool
	}{
		{"public", `,"private":false`, true},
		{"private", `,"private":true`, false},
		{"omitted", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, err := New(Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
				return respond(r, http.StatusOK, "application/json", `{"id":42,"full_name":"example/action"`+tc.field+`}`), nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, missing, err := client.repository(t.Context(), ref(t, "example/action@"+sha)); missing != nil || err != nil {
				t.Fatalf("repository = %v, %v", missing, err)
			}
			if got := client.mirrorAllowed("EXAMPLE/action"); got != tc.allowed {
				t.Fatalf("mirror allowed = %t, want %t", got, tc.allowed)
			}
		})
	}
}

func TestPrivateRepositoryCannotBeReclassifiedByAnonymousSuccess(t *testing.T) {
	t.Parallel()
	client, err := New(Options{Mirrors: references.AllowUnknownMirrors})
	if err != nil {
		t.Fatal(err)
	}
	client.listings.observeVisibility("example/action", new(true))
	client.listings.observeVisibility("example/action", new(false))
	if client.mirrorAllowed("example/action") {
		t.Fatal("known private repository became eligible for a mirror")
	}
}
