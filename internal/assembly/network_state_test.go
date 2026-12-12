package assembly

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
)

func TestNetworkStateListsFailedRequestsByCause(t *testing.T) {
	t.Parallel()
	ctx, _ := accounting.TrackRequests(t.Context())
	ctx = accounting.WithRequestOptions(ctx, accounting.RequestOptions{Purpose: "resolver", Priority: accounting.Enrichment, RequestKind: accounting.REST, QuotaPool: "core"})
	for _, status := range []int{http.StatusBadGateway, http.StatusOK, http.StatusBadGateway, http.StatusNotFound} {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/example/action", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := accounting.TrackHTTPAttempt(request, func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
	}
	state := networkState(ctx, nil, nil)
	want := []FailedRequestCount{
		{Host: "api.github.com", RequestKind: "rest", Purpose: "resolver", Cause: "HTTP 404", Count: 1},
		{Host: "api.github.com", RequestKind: "rest", Purpose: "resolver", Cause: "HTTP 502", Count: 2},
	}
	if state.Requests != 4 || state.Failures != 3 || !slices.Equal(state.FailedRequests, want) {
		t.Errorf("network state = %+v, want 4 requests, 3 failures and %+v", state, want)
	}
}
