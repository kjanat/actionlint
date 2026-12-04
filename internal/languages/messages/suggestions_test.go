package messages

import "testing"

func TestCloseKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		candidates []string
		want       string
	}{
		{"working-dir", []string{"run", "working-directory"}, "working-directory"},
		{"runs-no", []string{"runs-on", "needs"}, "runs-on"},
		{"RUNS-ON", []string{"runs-on"}, "runs-on"},
		{"working-di", []string{"working-directory"}, ""},
		{"working-dir", []string{"working-directory", "working-directive"}, ""},
		{"wat", []string{"wait", "way"}, ""},
		{"random", []string{"run", "working-directory"}, ""},
	} {
		if got := CloseKey(tc.name, tc.candidates); got != tc.want {
			t.Errorf("CloseKey(%q, %q) = %q, want %q", tc.name, tc.candidates, got, tc.want)
		}
	}
}
