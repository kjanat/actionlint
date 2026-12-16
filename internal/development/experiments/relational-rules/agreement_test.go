package relationalrules

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

const repositoryRoot = "../../../.."

var corpusDirectories = []string{
	"internal/development/tests/integration/workflow/testdata",
	".github/workflows",
}

type corpusWorkflow struct {
	path     string
	document *workflows.BoundDocument
}

var loadCorpus = sync.OnceValues(func() ([]corpusWorkflow, error) {
	var corpus []corpusWorkflow
	for _, directory := range corpusDirectories {
		err := filepath.WalkDir(filepath.Join(repositoryRoot, directory), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !isYAMLFile(path) {
				return err
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			parsed, _ := parser.ParseWorkflow(content)
			if parsed == nil {
				return nil
			}
			relative, err := filepath.Rel(repositoryRoot, path)
			if err != nil {
				return err
			}
			corpus = append(corpus, corpusWorkflow{path: filepath.ToSlash(relative), document: workflows.Bind(relative, string(content), parsed, false, "")})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return corpus, nil
})

func isYAMLFile(path string) bool {
	return strings.HasSuffix(path, ".yml") || strings.HasSuffix(path, ".yaml")
}

func nativeRuleFindings(document *workflows.BoundDocument) ([]string, error) {
	inputs := define.RuleInputs{Rules: checking.ConfigurationRules()}
	identifierVisitor := correctness.IdRule.NewVisitor(inputs)
	jobNeedsVisitor := correctness.JobNeedsRule.NewVisitor(inputs)
	workflow := document.Workflow()
	for _, job := range workflow.Jobs() {
		if err := identifierVisitor.VisitJobPre(job); err != nil {
			return nil, err
		}
	}
	if err := jobNeedsVisitor.VisitWorkflowPre(workflow); err != nil {
		return nil, err
	}
	var findings []string
	for _, finding := range slices.Concat(identifierVisitor.Errs(), jobNeedsVisitor.Errs()) {
		findings = append(findings, fmt.Sprintf("%s %d:%d %s", finding.Rule, finding.Start.Line, finding.Start.Column, finding.Message))
	}
	slices.Sort(findings)
	return findings, nil
}

func relationalQueryFindings(document *workflows.BoundDocument) []string {
	relations := ExportWorkflowRelations(document)
	var findings []string
	for _, finding := range slices.Concat(QueryIdentifierRuleFindings(relations), QueryJobNeedsRuleFindings(relations)) {
		findings = append(findings, fmt.Sprintf("%s %d:%d %s", finding.Rule, finding.Start.Line, finding.Start.Column, finding.Message))
	}
	slices.Sort(findings)
	return findings
}

func TestRelationalQueriesAgreeWithNativeRulesOnCorpus(t *testing.T) {
	t.Parallel()
	corpus, err := loadCorpus()
	if err != nil {
		t.Fatal(err)
	}
	if len(corpus) == 0 {
		t.Fatal("corpus is empty")
	}
	var nativeTotal, queryTotal, agreeing, workflowsWithFindings int
	for _, workflow := range corpus {
		native, err := nativeRuleFindings(workflow.document)
		if err != nil {
			t.Fatal(workflow.path, err)
		}
		query := relationalQueryFindings(workflow.document)
		nativeTotal += len(native)
		queryTotal += len(query)
		if len(native) > 0 {
			workflowsWithFindings++
		}
		if diff := cmp.Diff(native, query); diff != "" {
			t.Errorf("%s: native (-) and relational (+) findings differ:\n%s", workflow.path, diff)
			continue
		}
		agreeing += len(native)
	}
	t.Logf("workflows=%d workflows-with-findings=%d native-findings=%d query-findings=%d agreeing=%d", len(corpus), workflowsWithFindings, nativeTotal, queryTotal, agreeing)
}

func TestRelationalExportRecordsEveryFactKind(t *testing.T) {
	t.Parallel()
	source := `on: push
permissions:
  contents: read
env:
  GLOBAL: one
jobs:
  build:
    runs-on: ubuntu-latest
    permissions: write-all
    env:
      JOB: two
    steps:
      - id: checkout
        uses: actions/checkout@v4
  deploy:
    needs: [build]
    uses: ./.github/workflows/deploy.yml
`
	parsed, syntaxErrors := parser.ParseWorkflow([]byte(source))
	if len(syntaxErrors) > 0 {
		t.Fatal(syntaxErrors)
	}
	relations := ExportWorkflowRelations(workflows.Bind("workflow.yml", source, parsed, false, ""))
	summary := map[string][]string{}
	for _, job := range relations.JobDeclarations {
		summary["jobs"] = append(summary["jobs"], job.JobKey)
	}
	for _, edge := range relations.JobNeedsEdges {
		summary["needs"] = append(summary["needs"], edge.JobKey+"->"+edge.NeededJob.Text)
	}
	for _, step := range relations.StepDeclarations {
		summary["steps"] = append(summary["steps"], step.JobKey+"/"+step.Identifier.Text)
	}
	for _, use := range relations.ActionAndWorkflowUse {
		summary["uses"] = append(summary["uses"], use.Kind+":"+use.Uses)
	}
	for _, entry := range relations.EnvironmentEntries {
		summary["env"] = append(summary["env"], entry.Scope+"/"+entry.Name)
	}
	for _, grant := range relations.PermissionGrants {
		summary["permissions"] = append(summary["permissions"], grant.Declarer.Address+"/"+grant.Permission+"="+grant.Access)
	}
	want := map[string][]string{
		"jobs":        {"build", "deploy"},
		"needs":       {"deploy->build"},
		"steps":       {"build/checkout"},
		"uses":        {"action:actions/checkout@v4", "workflow:./.github/workflows/deploy.yml"},
		"env":         {"env/GLOBAL", `jobs["build"].env/JOB`},
		"permissions": {"$/contents=read", `jobs["build"]/*=write-all`},
	}
	if diff := cmp.Diff(want, summary); diff != "" {
		t.Fatal(diff)
	}
}

func TestRelationalCycleEvidenceDivergesFromDepthFirstSearch(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, source          string
		native, query         []string
		queryCycleIdentifiers []string
	}{
		{
			name: "self cycle",
			source: `jobs:
  build:
    needs: build
`,
			native:                []string{`job-needs 2:3 cyclic dependencies in "needs" job configurations are detected. detected cycle is "build" -> "build"`},
			query:                 []string{`job-needs 2:3 cyclic dependencies in "needs" job configurations are detected. detected cycle is "build" -> "build"`},
			queryCycleIdentifiers: []string{"build"},
		},
		{
			name: "two disjoint cycles",
			source: `jobs:
  z:
    needs: y
  y:
    needs: z
  a:
    needs: b
  b:
    needs: a
`,
			native:                []string{`job-needs 6:3 cyclic dependencies in "needs" job configurations are detected. detected cycle is "a" -> "b" -> "a"`},
			query:                 []string{`job-needs 2:3 cyclic dependencies in "needs" job configurations are detected. detected cycle is "z" -> "y" -> "z"`},
			queryCycleIdentifiers: []string{"z", "y"},
		},
		{
			name: "one component with a long and a short cycle",
			source: `jobs:
  a:
    needs: [b, c]
  b:
    needs: c
  c:
    needs: a
`,
			native:                []string{`job-needs 2:3 cyclic dependencies in "needs" job configurations are detected. detected cycle is "a" -> "b" -> "c" -> "a"`},
			query:                 []string{`job-needs 2:3 cyclic dependencies in "needs" job configurations are detected. detected cycle is "a" -> "c" -> "a"`},
			queryCycleIdentifiers: []string{"a", "c"},
		},
		{
			name: "missing job suppresses the cycle",
			source: `jobs:
  a:
    needs: b
  b:
    needs: [a, missing]
`,
			native: []string{`job-needs 4:3 job "b" needs job "missing" which does not exist in this workflow`},
			query:  []string{`job-needs 4:3 job "b" needs job "missing" which does not exist in this workflow`},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			parsed, _ := parser.ParseWorkflow([]byte(test.source))
			document := workflows.Bind("workflow.yml", test.source, parsed, false, "")
			native, err := nativeRuleFindings(document)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(test.native, native); diff != "" {
				t.Errorf("native findings:\n%s", diff)
			}
			if diff := cmp.Diff(test.query, relationalQueryFindings(document)); diff != "" {
				t.Errorf("relational findings:\n%s", diff)
			}
			var cycleIdentifiers []string
			for _, finding := range QueryJobNeedsRuleFindings(ExportWorkflowRelations(document)) {
				for _, member := range finding.Cycle {
					cycleIdentifiers = append(cycleIdentifiers, member.JobIdentifier)
				}
			}
			if diff := cmp.Diff(test.queryCycleIdentifiers, cycleIdentifiers); diff != "" {
				t.Errorf("cycle evidence:\n%s", diff)
			}
		})
	}
}

func BenchmarkNativeRulesOnCorpus(b *testing.B) {
	corpus, err := loadCorpus()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, workflow := range corpus {
			if _, err := nativeRuleFindings(workflow.document); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkDeclarationProjectionOnCorpus(b *testing.B) {
	corpus, err := loadCorpus()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, workflow := range corpus {
			workflow.document.Declarations()
		}
	}
}

func BenchmarkRelationalExportOnCorpus(b *testing.B) {
	corpus, err := loadCorpus()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, workflow := range corpus {
			ExportWorkflowRelations(workflow.document)
		}
	}
}

func BenchmarkRelationalExportAndQueriesOnCorpus(b *testing.B) {
	corpus, err := loadCorpus()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, workflow := range corpus {
			relationalQueryFindings(workflow.document)
		}
	}
}
