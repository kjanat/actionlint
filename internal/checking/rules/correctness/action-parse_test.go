package correctness

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/capturefixture/declarations"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/capturefixture/actions"

	"actionlint.kjanat.dev/v2/internal/input/references/actions/localactions"

	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

func TestMetadataParseFindingCarriesItsLookupRevision(t *testing.T) {
	t.Parallel()
	for _, mapped := range []bool{false, true} {
		t.Run(map[bool]string{false: "cache", true: "mapped resolver"}[mapped], func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			content := []byte("name: [\n")
			var reads atomic.Int32
			reader := files.New(t.Context(), func(string) ([]byte, error) {
				if reads.Add(1) != 1 {
					return []byte("name: changed\nruns: {using: composite, steps: []}\n"), nil
				}
				return content, nil
			}, nil)
			cache := actions.NewCache(t, root, nil, reader)
			var lookup localactions.ActionMetadataDocumentLookup = cache
			spec := "./broken"
			if mapped {
				lookup = localactions.NewResolver(cache, map[string]string{"./generated": "./broken"})
				spec = "./generated"
			}
			rule := NewRuleAction(t.Context(), InvalidActionReferenceRule.Base(), lookup, nil)
			step := &definition.Step{Exec: &definition.ExecAction{Uses: &definition.String{Value: spec, Pos: &sourcetext.Position{Line: 3, Column: 5}}}}
			if err := rule.VisitStep(declarations.Step(step)); err != nil {
				t.Fatal(err)
			}
			result, cached := cache.LookupMetadata("./broken")
			document, exists := cache.SourceDocument(result)
			findings := rule.Errs()
			if !cached || !exists || len(findings) != 1 || !findings[0].MetadataParseSource.Valid() || findings[0].MetadataParseSource != document.Capture().Revision() {
				t.Fatalf("finding was not bound at creation: findings=%+v source=%+v", findings, document)
			}
			if findings[0].Path != filepath.Join(root, "broken", "action.yml") || findings[0].Start.Line != 2 || findings[0].Start.Column != 1 || string(findings[0].Source.Content) != string(content) || findings[0].SuppressionOrigin == nil || findings[0].SuppressionOrigin.Lines.First != 3 || document.Address() != filepath.Join(root, "broken", "action.yml") || string(document.Content()) != string(content) || reads.Load() != 1 {
				t.Fatalf("parse finding lost its manifest position, its caller or reread source: finding=%+v reads=%d", findings[0], reads.Load())
			}
		})
	}
}

type metadataParseFailureLookup struct{ cause error }

func (lookup metadataParseFailureLookup) FindMetadataDocument(string) (localactions.MetadataResult, bool, localactions.SourceDocument, error) {
	return localactions.MetadataResult{}, false, localactions.SourceDocument{}, localactions.NewParseError("broken/action.yml", lookup.cause)
}

func TestMetadataParseFindingRejectsMissingCaptureAndInterruption(t *testing.T) {
	t.Parallel()
	for _, failure := range []error{errors.New("invalid YAML"), context.Canceled, context.DeadlineExceeded} {
		t.Run(failure.Error(), func(t *testing.T) {
			t.Parallel()
			rule := NewRuleAction(t.Context(), InvalidActionReferenceRule.Base(), metadataParseFailureLookup{cause: failure}, nil)
			err := rule.VisitStep(declarations.Step(&definition.Step{Exec: &definition.ExecAction{Uses: &definition.String{Value: "./broken", Pos: &sourcetext.Position{Line: 1, Column: 1}}}}))
			if !errors.Is(err, failure) || len(rule.Errs()) != 0 {
				t.Fatalf("unbound or interrupted parse became a finding: error=%v findings=%+v", err, rule.Errs())
			}
		})
	}
}
