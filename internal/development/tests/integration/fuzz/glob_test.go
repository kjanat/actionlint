package fuzz

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/filterpattern"
)

func fuzzFilterPattern(t *testing.T, text string, kind filterpattern.FilterPatternKind) {
	t.Helper()
	matcher, problems := filterpattern.ParseFilterPattern(text, kind)
	if (matcher == nil) == (len(problems) == 0) {
		t.Fatalf("pattern %q returned matcher %v with problems %v", text, matcher, problems)
	}
	for _, problem := range problems {
		if problem.Column < 0 || problem.Column > len([]rune(text)) {
			t.Fatalf("pattern %q reported column %d", text, problem.Column)
		}
	}
	if matcher != nil {
		matcher.MatchString(text)
	}
}

func FuzzGlobGitRef(f *testing.F) {
	f.Add([]byte("main"))
	f.Add([]byte("releases/**"))
	f.Add([]byte("v[0-9]+.*"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzFilterPattern(t, string(data), filterpattern.GitReferenceNameFilterPattern)
	})
}

func FuzzGlobFilePath(f *testing.F) {
	f.Add([]byte("**/*.go"))
	f.Add([]byte("!docs/**"))
	f.Add([]byte("src/[abc]/?.ts"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzFilterPattern(t, string(data), filterpattern.RepositoryFilePathFilterPattern)
	})
}

func FuzzGlobWorkflowName(f *testing.F) {
	f.Add([]byte("Build*"))
	f.Add([]byte("!Build [^a-z]+"))
	f.Add([]byte(`\[Build\]`))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzFilterPattern(t, string(data), filterpattern.WorkflowNameFilterPattern)
	})
}
