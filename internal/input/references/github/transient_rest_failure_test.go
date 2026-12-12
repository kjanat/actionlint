package github

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"

	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

func TestRESTReadRetriesOneTransientFailure(t *testing.T) {
	t.Parallel()
	const address = "api.github.com/repos/example/action"
	transportFailure := errors.New("connection reset by peer")
	for _, tc := range []struct {
		name         string
		firstStatus  int
		firstError   error
		secondStatus int
		wantRequests int
		wantBody     string
		wantReason   availability.Reason
		wantCauses   []accounting.FailureCause
	}{
		{name: "bad gateway recovers", firstStatus: http.StatusBadGateway, secondStatus: http.StatusOK, wantRequests: 2, wantBody: "ok", wantCauses: []accounting.FailureCause{{Cause: "HTTP 502", Count: 1}}},
		{name: "transport failure recovers", firstError: transportFailure, secondStatus: http.StatusOK, wantRequests: 2, wantBody: "ok", wantCauses: []accounting.FailureCause{{Cause: accounting.TransportCause, Count: 1}}},
		{name: "service stays unavailable", firstStatus: http.StatusServiceUnavailable, secondStatus: http.StatusServiceUnavailable, wantRequests: 2, wantReason: availability.FailedReason, wantCauses: []accounting.FailureCause{{Cause: "HTTP 503", Count: 2}}},
		{name: "missing repository", firstStatus: http.StatusNotFound, wantRequests: 1, wantReason: availability.InaccessibleReason, wantCauses: []accounting.FailureCause{{Cause: "HTTP 404", Count: 1}}},
		{name: "denied", firstStatus: http.StatusForbidden, wantRequests: 1, wantReason: availability.DeniedReason, wantCauses: []accounting.FailureCause{{Cause: "HTTP 403", Count: 1}}},
		{name: "timeout", firstError: context.DeadlineExceeded, wantRequests: 1, wantReason: availability.FailedReason, wantCauses: []accounting.FailureCause{{Cause: accounting.TimeoutCause, Count: 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				reads := 0
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					reads++
					if reads == 1 {
						if tc.firstError != nil {
							return nil, tc.firstError
						}
						return respond(r, tc.firstStatus, "", "ok"), nil
					}
					return respond(r, tc.secondStatus, "", "ok"), nil
				}}
				client, err := New(Options{Transport: hosts})
				if err != nil {
					t.Fatal(err)
				}
				ctx, tracker := accounting.TrackRequests(t.Context())
				transferReady := make(chan struct{})
				body, missing, err := client.getWithTransferReady(ctx, "https://"+address, false, transferReady)
				if err != nil {
					t.Fatal(err)
				}
				select {
				case <-transferReady:
				default:
					t.Error("the first attempt did not announce its transfer slot")
				}
				if got := hosts.recorded(); len(got) != tc.wantRequests {
					t.Errorf("requests = %v, want %d", got, tc.wantRequests)
				}
				if string(body) != tc.wantBody {
					t.Errorf("body = %q, want %q", body, tc.wantBody)
				}
				reason := availability.Reason("")
				if missing != nil {
					reason = missing.Reason()
				}
				if reason != tc.wantReason {
					t.Errorf("reason = %q, want %q", reason, tc.wantReason)
				}
				groups := tracker.Statistics().Requests
				if len(groups) != 1 || groups[0].Attempts != uint64(tc.wantRequests) {
					t.Fatalf("request groups = %+v, want one group with %d attempts", groups, tc.wantRequests)
				}
				if got := groups[0].FailureCauses; len(got) != len(tc.wantCauses) || len(got) == 1 && got[0] != tc.wantCauses[0] {
					t.Errorf("failure causes = %+v, want %+v", got, tc.wantCauses)
				}
			})
		})
	}
}

func TestRESTReadStopsRetryingWhenLookupIsCanceled(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			cancel()
			return respond(r, http.StatusBadGateway, "", ""), nil
		}}
		client, err := New(Options{Transport: hosts})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := client.get(ctx, "https://api.github.com/repos/example/action", false); len(hosts.recorded()) != 1 {
			t.Errorf("requests = %v, error = %v, want one request", hosts.recorded(), err)
		}
	})
}
