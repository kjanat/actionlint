package results_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
	validator "github.com/santhosh-tekuri/jsonschema/v6"
)

func TestActionMetadataReportContract(t *testing.T) {
	t.Parallel()
	schemaBytes, err := os.ReadFile("schemas/results/v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schemaDocument any
	if err := json.Unmarshal(schemaBytes, &schemaDocument); err != nil {
		t.Fatal(err)
	}
	compiler := validator.NewCompiler()
	const schemaURL = "https://example.com/actionlint-result.schema.json"
	if err := compiler.AddResource(schemaURL, schemaDocument); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(schemaURL)
	if err != nil {
		t.Fatal(err)
	}

	request, err := actions.ParseReference("github.com", "owner/repository@v1")
	if err != nil {
		t.Fatal(err)
	}
	known, err := repository.KnownID(42)
	if err != nil {
		t.Fatal(err)
	}
	route, err := actions.RefRoute("refs/tags/v1")
	if err != nil {
		t.Fatal(err)
	}
	problem := actionmeta.MetadataProblem{Code: actionmeta.CodeInvalidFieldType, Message: "metadata unavailable", Path: "action.yml", Start: sourcetext.Position{}, End: sourcetext.Position{}}
	reports := []actions.MetadataReport{
		(actions.Coverage{Reference: "owner/repository@v1", Availability: actions.MissingMetadata(availability.Offline())}).Report(),
	}
	for _, id := range []repository.ID{known, {}} {
		identity, err := actions.NewIdentity("github.com", "owner/repository", id, "0123456789abcdef0123456789abcdef01234567", "")
		if err != nil {
			t.Fatal(err)
		}
		selection, err := actions.NewReferenceSelection(request, identity, "0123456789abcdef0123456789abcdef01234567", route, "2026-10-31T00:00:00Z")
		if err != nil {
			t.Fatal(err)
		}
		manifest, err := actions.NewManifestFile(selection, "action.yml", []byte("name: Example\n"))
		if err != nil {
			t.Fatal(err)
		}
		dockerfile, err := actions.DockerfileOnly(selection)
		if err != nil {
			t.Fatal(err)
		}
		reports = append(reports,
			(actions.Coverage{Reference: "owner/repository@v1", Availability: actions.ManifestMetadataAvailability(dockerfile)}).Report(),
			(actions.Coverage{Reference: "owner/repository@v1", Availability: actions.ManifestMetadataAvailability(manifest)}).Report(),
			(actions.Coverage{Reference: "owner/repository@v1", Availability: actions.InvalidMetadata(manifest, []actionmeta.MetadataProblem{problem})}).Report(),
		)
	}

	withID := 0
	for _, report := range reports {
		encoded, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), `"repository_id":42`) {
			withID++
		} else if strings.Contains(string(encoded), `repository_id`) {
			t.Fatalf("report encodes an unknown repository ID: %s", encoded)
		}
		data, err := json.Marshal(map[string]any{
			"schema_version": 1, "completed": true, "status": "success", "exit_code": 0,
			"file_count": 0, "diagnostics": []any{}, "configurations": []any{}, "hints": []any{},
			"action_metadata": []actions.MetadataReport{report},
		})
		if err != nil {
			t.Fatal(err)
		}
		var value any
		if err := json.Unmarshal(data, &value); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(value); err != nil {
			t.Fatalf("%s report violates the result schema: %v\n%s", report.State, err, data)
		}
	}
	if withID != 3 {
		t.Fatalf("%d reports carry the known repository ID, want 3", withID)
	}

	const resultPrefix = `{"schema_version":1,"completed":true,"status":"success","exit_code":0,"file_count":0,"diagnostics":[],"configurations":[],"hints":[],"action_metadata":[`
	const resultSuffix = `]}`
	for _, record := range []string{
		`{"reference":"owner/repository@v1","state":"available","host":"github.com","repository":"owner/repository","commit":"0123456789abcdef0123456789abcdef01234567","manifest":"action.yml","selected_object":"0123456789abcdef0123456789abcdef01234567"}`,
		`{"reference":"owner/repository@v1","state":"invalid","host":"github.com","repository":"owner/repository","commit":"0123456789abcdef0123456789abcdef01234567","manifest":"action.yml","selected_object":"0123456789abcdef0123456789abcdef01234567","problems":[{"message":"bad","path":"action.yml","start":{"line":1,"column":1},"end":{"line":1,"column":2}}]}`,
	} {
		var value any
		if err := json.Unmarshal([]byte(resultPrefix+record+resultSuffix), &value); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(value); err != nil {
			t.Fatalf("schema rejected a record without a repository ID: %v\n%s", err, record)
		}
	}
	for _, malformedRecord := range []string{
		`{"reference":"owner/repository@v1","state":"unknown"}`,
		`{"reference":"owner/repository@v1","state":"unavailable","reason":"invented"}`,
		`{"reference":"owner/repository@v1","state":"unavailable","reason":"not-found","dockerfile_only":true}`,
		`{"reference":"owner/repository@v1","state":"unavailable","reason":"denied","dockerfile_only":true,"host":"github.com","repository":"owner/repository","commit":"0123456789abcdef0123456789abcdef01234567","selected_object":"0123456789abcdef0123456789abcdef01234567"}`,
		`{"reference":"owner/repository@v1","state":"available","host":"github.com","repository":"owner/repository","repository_id":42,"commit":"0123456789abcdef0123456789abcdef01234567","manifest":"action.yml","selected_object":"0123456789abcdef0123456789abcdef01234567","reason":"offline"}`,
		`{"reference":"owner/repository@v1","state":"invalid","host":"github.com","repository":"owner/repository","repository_id":42,"commit":"0123456789abcdef0123456789abcdef01234567","manifest":"action.yml","selected_object":"0123456789abcdef0123456789abcdef01234567","problems":[]}`,
		`{"reference":"owner/repository@v1","state":"invalid","host":"github.com","repository":"owner/repository","repository_id":42,"commit":"0123456789abcdef0123456789abcdef01234567","manifest":"action.yml","selected_object":"0123456789abcdef0123456789abcdef01234567","problems":[{"message":"bad","path":"action.yml","start":{"line":-1,"column":0},"end":{"line":0,"column":0}}]}`,
	} {
		data := []byte(resultPrefix + malformedRecord + resultSuffix)
		var value any
		if err := json.Unmarshal(data, &value); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(value); err == nil {
			t.Fatalf("schema accepted malformed action metadata: %s", malformedRecord)
		}
	}
}
