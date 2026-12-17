package actionmeta

import (
	"strings"
	"testing"
)

func TestActionMetadataInsertionDuplicates(t *testing.T) {
	t.Parallel()
	for _, section := range []string{"env", "with"} {
		for _, directive := range []string{"${{ insert }}", "${{insert}}"} {
			for _, tc := range []struct {
				name, mapping                                string
				duplicates, unsupported, rejectedCollections int
			}{
				{"direct", `{FOO: one, FOO: two}`, 1, 0, 0},
				{"before", `{FOO: one, INSERT: "${{ fromJSON('{\"FOO\":\"two\"}') }}"}`, 1, 0, 0},
				{"after", `{INSERT: "${{ fromJSON('{\"FOO\":\"one\"}') }}", FOO: two}`, 1, 0, 0},
				{"between insertions", `{INSERT: "${{ fromJSON('{\"FOO\":\"one\"}') }}", INSERT: "${{ fromJSON('{\"FOO\":\"two\"}') }}"}`, 1, 0, 0},
				{"literal mapping", `{FOO: one, INSERT: {FOO: two}}`, 0, 0, 1},
				{"nested literal mapping", `{FOO: one, INSERT: {INSERT: {FOO: two}}}`, 0, 0, 1},
				{"literal mapping with a constant key", `{FOO: one, INSERT: {"${{ 'FOO' }}": two}}`, 0, 0, 1},
				{"alias", `{INSERT: &values {FOO: one}, FOO: two, INSERT: *values}`, 1, 2, 1},
				{"distinct", `{FOO: one, INSERT: "${{ fromJSON('{\"BAR\":\"two\"}') }}"}`, 0, 0, 0},
				{"unknown", `{FOO: one, INSERT: '${{ inputs.extra }}'}`, 0, 0, 0},
			} {
				t.Run(section+"/"+directive+"/"+tc.name, func(t *testing.T) {
					t.Parallel()
					mapping := strings.ReplaceAll(tc.mapping, "INSERT", "'"+directive+"'")
					source := "name: test\ndescription: test\ninputs:\n  extra:\n    description: extra\nruns:\n  using: composite\n  steps:\n    - uses: example/action@v1\n      " + section + ": " + mapping + "\n    - uses: example/action@v1\n      " + section + ": {FOO: separate}\n"
					meta, err := ParseActionMetadata("action.yml", []byte(source))
					if err != nil {
						t.Fatal(err)
					}
					errs := Validate(meta).Problems
					if len(errs) != tc.duplicates+tc.unsupported+tc.rejectedCollections {
						t.Fatalf("want %d duplicates, %d unsupported-syntax errors and %d rejected collections, got %v", tc.duplicates, tc.unsupported, tc.rejectedCollections, errs)
					}
					var duplicates, unsupported, rejectedCollections int
					for _, err := range errs {
						if err.Code == CodeInvalidFieldType {
							rejectedCollections++
							if err.Message != `"${{ insert }}" takes an expression, and the runner fails the step that uses the action for a mapping at "runs.steps[0].`+section+`" in action metadata` || err.Start.Line != 10 {
								t.Fatalf("unexpected rejected collection location or message: %v", err)
							}
							continue
						}
						if strings.Contains(err.Message, "YAML anchors") || strings.Contains(err.Message, "YAML aliases") {
							unsupported++
							if err.Start.Line != 10 {
								t.Fatalf("unsupported alias lost source location: %v", err)
							}
							continue
						}
						duplicates++
						if !strings.Contains(err.Message, `duplicate key "FOO"`) || !strings.Contains(err.Message, "runs.steps[0]."+section) || err.Start.Line != 10 {
							t.Fatalf("unexpected duplicate location or message: %v", err)
						}
					}
					if duplicates != tc.duplicates || unsupported != tc.unsupported || rejectedCollections != tc.rejectedCollections {
						t.Fatalf("got %d duplicates, %d unsupported-syntax errors and %d rejected collections, want %d, %d and %d", duplicates, unsupported, rejectedCollections, tc.duplicates, tc.unsupported, tc.rejectedCollections)
					}
				})
			}
		}
	}
}
