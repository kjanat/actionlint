package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"

	"actionlint.kjanat.dev/v2/internal/development/generators/event-triggers/sources"
	"actionlint.kjanat.dev/v2/internal/model/workflows/permissions"
)

type pinnedSchemaDefinitions = map[string]map[string]any

func pinnedUpstreamFilesWithChangedSchema(t *testing.T, updateManifestDigest bool, change func(definitions pinnedSchemaDefinitions)) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	for _, name := range []string{"manifest.json", "workflow-v1.0.json"} {
		contents, err := fs.ReadFile(sources.PinnedUpstreamFiles, name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = &fstest.MapFile{Data: contents}
	}
	var schema struct {
		Definitions pinnedSchemaDefinitions `json:"definitions"`
	}
	if err := json.Unmarshal(files["workflow-v1.0.json"].Data, &schema); err != nil {
		t.Fatal(err)
	}
	change(schema.Definitions)
	schemaContents, err := json.Marshal(schema, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	files["workflow-v1.0.json"].Data = schemaContents
	if updateManifestDigest {
		pinnedDigest := pinnedWorkflowSchemaDigest(t)
		if !strings.Contains(string(files["manifest.json"].Data), pinnedDigest) {
			t.Fatal("manifest lacks the pinned schema digest")
		}
		changedDigest := sha256.Sum256(schemaContents)
		files["manifest.json"].Data = []byte(strings.Replace(string(files["manifest.json"].Data), pinnedDigest, hex.EncodeToString(changedDigest[:]), 1))
	}
	return files
}

func renamePinnedSchemaDefinition(definitions pinnedSchemaDefinitions, from, to string) {
	definitions[to] = definitions[from]
	delete(definitions, from)
}

func appendPinnedSchemaAlternative(definitions pinnedSchemaDefinitions, definitionName, alternative string) {
	alternatives, _ := definitions[definitionName]["one-of"].([]any)
	definitions[definitionName]["one-of"] = append(slices.Clone(alternatives), alternative)
}

func TestChangedPinnedSchemaStopsGenerationWithTheSameErrorEveryRun(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name                 string
		updateManifestDigest bool
		change               func(definitions pinnedSchemaDefinitions)
		wantPrefix           string
		wantContains         string
	}{
		{"schema bytes changed without a new digest", false, func(definitions pinnedSchemaDefinitions) {
			definitions["permissions"]["description"] = "changed"
		}, "pinned source digest mismatch: workflow-v1.0.json", ""},
		{"renamed level definition", true, func(definitions pinnedSchemaDefinitions) {
			renamePinnedSchemaDefinition(definitions, "permission-level-any", "permission-level-every")
		}, `permission scope "actions": unknown permission level definition "permission-level-any"`, ""},
		{"renamed mapping definition", true, func(definitions pinnedSchemaDefinitions) {
			renamePinnedSchemaDefinition(definitions, "permissions-mapping", "permissions-map")
		}, `runner workflow schema has no definition "permissions-mapping"`, ""},
		{"extra unsupported level", true, func(definitions pinnedSchemaDefinitions) {
			definitions["permission-level-admin"] = map[string]any{"string": map[string]any{"constant": "admin"}}
			appendPinnedSchemaAlternative(definitions, "permission-level-any", "permission-level-admin")
		}, `permission scope "actions": permission level definition "permission-level-admin" has unsupported constant "admin"; supported constants are read, write, none`, ""},
		{"shorthand inside a scope level", true, func(definitions pinnedSchemaDefinitions) {
			appendPinnedSchemaAlternative(definitions, "permission-level-any", "permission-level-shorthand-read-all")
		}, `permission scope "actions": permission level definition "permission-level-shorthand-read-all" has unsupported constant "read-all"`, ""},
		{"two-step cycle", true, func(definitions pinnedSchemaDefinitions) {
			definitions["permission-level-loop"] = map[string]any{"one-of": []any{"permission-level-any"}}
			appendPinnedSchemaAlternative(definitions, "permission-level-any", "permission-level-loop")
		}, `permission scope "actions": permission level definition "permission-level-any" refers to itself`, ""},
		{"level reached through two paths", true, func(definitions pinnedSchemaDefinitions) {
			appendPinnedSchemaAlternative(definitions, "permission-level-any", "permission-level-read-or-no-access")
		}, `permission scope "actions": permission level definition "permission-level-any" lists "read" twice`, ""},
		{"string definition without a constant", true, func(definitions pinnedSchemaDefinitions) {
			definitions["permission-level-read"] = map[string]any{"string": map[string]any{"require-non-empty": true}}
		}, `permission scope "actions": permission level definition "permission-level-read": `, `unknown object member name "require-non-empty"`},
		{"loose mapping without properties", true, func(definitions pinnedSchemaDefinitions) {
			definitions["permissions-mapping"]["mapping"] = map[string]any{"loose-key-type": "non-empty-string", "loose-value-type": "permission-level-any"}
		}, `runner workflow schema definition "permissions-mapping": `, `unknown object member name "loose-key-type"`},
		{"loose value type beside properties", true, func(definitions pinnedSchemaDefinitions) {
			mapping, _ := definitions["permissions-mapping"]["mapping"].(map[string]any)
			mapping["loose-key-type"] = "non-empty-string"
			mapping["loose-value-type"] = "permission-level-any"
		}, `runner workflow schema definition "permissions-mapping": `, `unknown object member name "loose-key-type"`},
		{"scope type is null", true, func(definitions pinnedSchemaDefinitions) {
			mapping, _ := definitions["permissions-mapping"]["mapping"].(map[string]any)
			properties, _ := mapping["properties"].(map[string]any)
			properties["contents"] = map[string]any{"type": nil}
		}, `permission scope "contents": missing definition reference`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			files := pinnedUpstreamFilesWithChangedSchema(t, test.updateManifestDigest, test.change)
			var firstError string
			for run := range 5 {
				_, err := renderGeneratedPermissionScopesSource(files)
				if err == nil {
					t.Fatal("changed schema generated a table")
				}
				if !strings.HasPrefix(err.Error(), test.wantPrefix) || !strings.Contains(err.Error(), test.wantContains) {
					t.Fatalf("wanted an error starting with %q and containing %q; got %v", test.wantPrefix, test.wantContains, err)
				}
				if run == 0 {
					firstError = err.Error()
				} else if err.Error() != firstError {
					t.Fatalf("error changed between runs: %q, then %q", firstError, err)
				}
			}
		})
	}
}

func TestChangedManifestDigestStopsGeneration(t *testing.T) {
	t.Parallel()
	files := pinnedUpstreamFilesWithChangedSchema(t, false, func(pinnedSchemaDefinitions) {})
	files["manifest.json"].Data = []byte(strings.Replace(string(files["manifest.json"].Data), pinnedWorkflowSchemaDigest(t), strings.Repeat("0", 64), 1))
	if _, err := renderGeneratedPermissionScopesSource(files); err == nil || err.Error() != "pinned source digest mismatch: workflow-v1.0.json" {
		t.Fatalf("wanted a digest mismatch; got %v", err)
	}
}

func pinnedWorkflowSchemaDigest(t *testing.T) string {
	t.Helper()
	schema, err := loadPinnedRunnerWorkflowSchema(sources.PinnedUpstreamFiles)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(schema.Contents)
	return hex.EncodeToString(digest[:])
}

func TestExtraNestingLevelKeepsTheCommittedTable(t *testing.T) {
	t.Parallel()
	files := pinnedUpstreamFilesWithChangedSchema(t, true, func(definitions pinnedSchemaDefinitions) {
		renamePinnedSchemaDefinition(definitions, "permission-level-any", "permission-level-nested")
		definitions["permission-level-any"] = map[string]any{"one-of": []any{"permission-level-nested"}}
	})
	generated, err := renderGeneratedPermissionScopesSource(files)
	if err != nil {
		t.Fatal(err)
	}
	committed, err := os.ReadFile("../../../model/workflows/permissions/scopes.gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(strings.ReplaceAll(string(committed), "\r\n", "\n"), string(generated)); diff != "" {
		t.Fatal(diff)
	}
}

func TestAddedSchemaLevelChangesOnlyThatScope(t *testing.T) {
	t.Parallel()
	files := pinnedUpstreamFilesWithChangedSchema(t, true, func(definitions pinnedSchemaDefinitions) {
		definitions["permission-level-write-or-no-access"]["one-of"] = []any{"permission-level-read", "permission-level-write", "permission-level-no-access"}
	})
	schema, err := loadPinnedRunnerWorkflowSchema(files)
	if err != nil {
		t.Fatal(err)
	}
	have, err := parsePermissionScopesFromRunnerWorkflowSchema(schema.Contents)
	if err != nil {
		t.Fatal(err)
	}
	want := permissions.Scopes()
	for scopeName, levels := range want {
		if slices.Equal(levels, []string{"write", "none"}) {
			want[scopeName] = []string{"read", "write", "none"}
		}
	}
	if diff := cmp.Diff(want, have); diff != "" {
		t.Fatal(diff)
	}
	if !slices.Equal(have["copilot-requests"], []string{"read", "write", "none"}) {
		t.Fatalf("copilot-requests levels: %v", have["copilot-requests"])
	}
}
