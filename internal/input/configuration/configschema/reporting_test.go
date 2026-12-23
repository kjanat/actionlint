package configschema

import "testing"

func TestReportingDefaultsSchema(t *testing.T) {
	t.Parallel()
	schema := compile(t)
	for _, tc := range []struct {
		name, source string
		valid        bool
	}{
		{"valid", `{"output":{"formats":["github","pretty"],"log-level":"warn","summary":false,"network-stats":false,"quiet":false},"lint":{"experimental":true}}`, true},
		{"invalid format", `{"output":{"formats":["bad"]}}`, false},
		{"info level", `{"output":{"log-level":"info"}}`, true},
		{"error level", `{"output":{"log-level":"error"}}`, true},
		{"silent level", `{"output":{"log-level":"silent"}}`, true},
		{"invalid level", `{"output":{"log-level":"verbose"}}`, false},
		{"removed debug level", `{"output":{"log-level":"debug"}}`, false},
		{"removed none level", `{"output":{"log-level":"none"}}`, false},
		{"invalid summary", `{"output":{"summary":"false"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := schema.Validate([]byte(tc.source))
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
		})
	}
}
