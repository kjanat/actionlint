package filterpattern

import (
	"fmt"
	"strings"
	"testing"
)

var allFilterPatternKinds = map[string]FilterPatternKind{
	"ref":      GitReferenceNameFilterPattern,
	"path":     RepositoryFilePathFilterPattern,
	"workflow": WorkflowNameFilterPattern,
}

func problemsOf(text string, kind FilterPatternKind) []FilterPatternProblem {
	_, problems := ParseFilterPattern(text, kind)
	return problems
}

func expectProblems(t *testing.T, label, text string, problems []FilterPatternProblem, expected []string) {
	t.Helper()
	if len(problems) != len(expected) {
		t.Fatalf("wanted %d problems from %s pattern %q but got %d: %v", len(expected), label, text, len(problems), problems)
	}
	for i, problem := range problems {
		if !strings.Contains(problem.Message, expected[i]) {
			t.Errorf("problem %d at column %d from %s pattern %q does not contain expected string:\n  want: %s\n  have: %s", i+1, problem.Column, label, text, expected[i], problem.Message)
		}
	}
}

func TestFilterPatternAcceptedByEveryKind(t *testing.T) {
	t.Parallel()
	for _, input := range []string{
		"a",
		"abc/def",
		"[ab]",
		"[a-z]",
		"[a-zA-Z]",
		"[xA-Zy0-9z]",
		"[xy][A-Z][yz][0-9][zx]",
		"xy[A-Z]yz[0-9]zx",
		"[A-z]",
		"[^x]",
		"[^a-z]+",
		"*",
		"**",
		"*/*",
		"*/**",
		"a?",
		"a+",
		`\+`,
		`\!`,
		`foo\!bar`,
		`\]`,
		"a]",
		"[a-z]+",
		"[a-z]?",
		"*.*.*-**",
		"!a",
		"a!",
		"a!+",
		"a!?",
		"!*",
		"feature/*",
		"feature/**",
		"main",
		"releases/mona-the-octcat",
		"*feature",
		"v2*",
		"v[12].[0-9]+.[0-9]+",
		"a.?.b",
		"a..?",
		"a@?{",
		"**/**/x",
		// `git check-ref-format refs/heads/@` and `git check-ref-format refs/tags/@` exit 0.
		"@",
		"?",
		"!?",
		"?a",
		"+a",
		"!?a",
		"!+a",
		"?/a",
		"?*",
		"**/",
		"!**/",
		"**/**/",
		"a/**/",
		"x**/y",
		"**//a",
		"**/./a",
	} {
		for label, kind := range allFilterPatternKinds {
			if problems := problemsOf(input, kind); len(problems) != 0 {
				t.Errorf("%s pattern %q caused %d problems: %v", label, input, len(problems), problems)
			}
		}
	}
}

func TestFilterPatternAcceptedForPathsAndWorkflowNames(t *testing.T) {
	t.Parallel()
	for _, input := range []string{
		`\[\?\*\+\\`,
		`\\`,
		`\++\\?`,
		"foo bar",
		"~/foo",
		"foo:bar",
		"foo^bar",
		"*.jsx?",
		"*.js",
		"**.js",
		"docs/*",
		"docs/**",
		"docs/**/*.md",
		"**/docs/**",
		"**/README.md",
		"**/*src/**",
		"*/*-post.md",
		"**/migrate-*.sql",
		"!README.md",
		".foo.txt",
		"..foo.txt",
		"foo/.bar",
		"foo/...",
		"foo..bar",
		"foo.lock",
		"a/.+/b",
		"a/b?/c",
	} {
		for _, kind := range []FilterPatternKind{RepositoryFilePathFilterPattern, WorkflowNameFilterPattern} {
			if problems := problemsOf(input, kind); len(problems) != 0 {
				t.Errorf("pattern %q of kind %d caused problems: %v", input, kind, problems)
			}
		}
	}
}

func TestFilterPatternSyntaxProblems(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		what     string
		input    string
		expected []string
	}{
		{"empty", "", []string{"glob pattern cannot be empty"}},
		{"nothing after negate", "!", []string{"at least one character must follow !"}},
		{"? following ?", "a??", []string{"the preceding character must not be special character"}},
		// On github.com, a push `paths`, `branches` or `tags` entry of only `+`, and `!+` after `**`, matched no changed file, branch or tag, including the branch and the tag named `+`.
		{"only +", "+", []string{"a pattern of only + matches nothing"}},
		{"negated only +", "!+", []string{"a pattern of only + matches nothing"}},

		// On github.com, each push `paths` entry `*?w.txt`, `??w.txt`, `?+w.txt`, `+?w.txt`, `++w.txt`, `*+w.txt`, `w++.txt` and `!+?w.txt` failed every run with a workflow file issue.
		{"? following special character", "*?w.txt", []string{"the preceding character must not be special character"}},
		{"? following leading ?", "??w.txt", []string{"the preceding character must not be special character"}},
		{"+ following leading ?", "?+w.txt", []string{"the preceding character must not be special character"}},
		{"? following leading +", "+?w.txt", []string{"the preceding character must not be special character"}},
		{"+ following leading +", "++w.txt", []string{"the preceding character must not be special character"}},
		{"? following negated leading +", "!+?w.txt", []string{"the preceding character must not be special character"}},
		{"+ following special character", "*+w.txt", []string{"the preceding character must not be special character"}},
		{"+ following +", "w++.txt", []string{"the preceding character must not be special character"}},

		{"+ following **", "**+", []string{"the preceding character must not be special character"}},
		{"empty match", "[]", []string{"character match must not be empty"}},
		{"empty negated match", "[^]", []string{"character match must not be empty"}},
		{"missing ] with empty match", "[", []string{"missing ]"}},
		{"missing ]", "[a", []string{"missing ]"}},
		{"missing ] with range", "[a-c", []string{"missing ]"}},
		{"missing end of range", "[a-]", []string{"end of range is missing"}},
		{"EOF inside range", "[a-", []string{"missing ]"}},
		{"invalid range", "[b-a]", []string{"start of range 'b' (98) is larger than end of range 'a' (97)"}},
		{"range from digit to letter", "[0-Z]", []string{"range 0-Z must start and end with two letters or two digits"}},
		{"range from lower to upper case", "[a-Z]", []string{"start of range 'a' (97) is larger than end of range 'Z' (90)"}},
		{"leading dash", "[-a]", []string{"unexpected character '-' while checking character match []"}},
		{"underscore and dot", "[_.]", []string{"unexpected character '_'", "unexpected character '.'"}},
		{"bang inside match", "[!x]", []string{"unexpected character '!'"}},
		{"caret after the first member", "[a^]", []string{"unexpected character '^'"}},
		{"backslash inside match", `[a\]]`, []string{`unexpected character '\\'`}},
		{
			"multiple errors",
			"+?[][a-]*+[b",
			[]string{
				"the preceding character must not be special character",
				"character match must not be empty",
				"end of range is missing",
				"the preceding character must not be special character",
				"missing ]",
			},
		},
	}
	for label, kind := range allFilterPatternKinds {
		for _, tc := range testCases {
			expectProblems(t, label+" "+tc.what, tc.input, problemsOf(tc.input, kind), tc.expected)
		}
	}
}

// On github.com, a push with `tags: ['v[1]']` ran.
func TestFilterPatternAcceptsASingleCharacterClass(t *testing.T) {
	t.Parallel()
	for label, kind := range allFilterPatternKinds {
		expectProblems(t, label, "[x]", problemsOf("[x]", kind), nil)
	}
}

// On github.com, a push with a line break in a `paths` entry ran.
func TestFilterPatternLineBreaks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what     string
		input    string
		kind     FilterPatternKind
		expected []string
	}{
		{"newline in ref pattern", "foo\nbar", GitReferenceNameFilterPattern, []string{"newline cannot be contained"}},
		{`\r in ref pattern`, "foo\rbar", GitReferenceNameFilterPattern, []string{`'\r'`}},
		{`\r\n in ref pattern`, "foo\r\nbar", GitReferenceNameFilterPattern, []string{`'\n'`}},
		{"newline in workflow name pattern", "foo\nbar", WorkflowNameFilterPattern, []string{"newline cannot be contained"}},
		{"newline in path pattern", "foo\nbar", RepositoryFilePathFilterPattern, nil},
		{"trailing newline in path pattern", "foo.txt\n", RepositoryFilePathFilterPattern, nil},
		{`\r\n in path pattern`, "foo\r\nbar", RepositoryFilePathFilterPattern, nil},
	} {
		expectProblems(t, tc.what, tc.input, problemsOf(tc.input, tc.kind), tc.expected)
	}
}

func TestFilterPatternGitReferenceNameProblems(t *testing.T) {
	t.Parallel()
	const characterReason = "ref name cannot contain spaces, ~, ^, :, [, ?, *"
	const escapeReason = `only special characters [, ], ?, +, *, \, ! can be escaped with \`
	for _, tc := range []struct {
		what     string
		input    string
		expected []string
	}{
		{"start with /", "/foo", []string{"ref name must not start with /"}},
		{"negated start with /", "!/foo", []string{"ref name must not start with /"}},
		{"end with /", "foo/", []string{"ref name must not end with / and ."}},
		{"end with .", "foo.", []string{"ref name must not end with / and ."}},
		{"end with repeated .", "foo.+", []string{"ref name must not end with / and ."}},
		{"start with / after leading +", "+/foo", []string{"ref name must not start with /"}},
		{"consecutive slashes", "foo//bar", []string{"ref name cannot contain consecutive slashes"}},
		{"two dots", "foo..bar", []string{"ref name cannot contain two consecutive dots"}},
		{"dot repeated after dot", "foo..+bar", []string{"ref name cannot contain two consecutive dots"}},
		{"component starts with dot", "foo/.bar", []string{"a slash-separated component of a ref name cannot begin with ."}},
		{"first component starts with dot", ".foo", []string{"a slash-separated component of a ref name cannot begin with ."}},
		{"component ends with .lock", "foo.lock/bar", []string{"a slash-separated component of a ref name cannot end with .lock"}},
		{"last component ends with .lock", "*.lock", []string{"a slash-separated component of a ref name cannot end with .lock"}},
		{"at brace", "foo@{bar", []string{"ref name cannot contain @{"}},
		{"delete character", "foo\x7fbar", []string{"ref name cannot contain ASCII control characters"}},
		{"control character", "foo\x01bar", []string{"ref name cannot contain ASCII control characters"}},
		{"escaped backslash", `foo\\bar`, []string{`ref name cannot contain \`}},
		{"escaped special chars", `\[\?\*`, []string{characterReason, characterReason, characterReason}},
		{"escaped non-special character", `\d`, []string{escapeReason}},
		{"prohibited characters for ref names", " \t~^:", []string{characterReason, characterReason, characterReason, characterReason, characterReason}},
		{
			"regular expression string",
			`/^v\d+\.\d+\.(x|\d+)$/`,
			[]string{
				"ref name must not start with /",
				characterReason,
				escapeReason,
				escapeReason,
				escapeReason,
				escapeReason,
				escapeReason,
				"ref name must not end with / and .",
			},
		},
		{"syntax and ref problems together", "/foo[", []string{"ref name must not start with /", "missing ]"}},
	} {
		expectProblems(t, tc.what, tc.input, problemsOf(tc.input, GitReferenceNameFilterPattern), tc.expected)
	}
}

// On github.com, push paths filters `docs/`, `foo//bar.txt`, `foo/./bar.txt`, `foo/../foo/bar.txt` and `foo/../root.txt` started no run for changes to `docs/a.md`, `foo/bar.txt` and `root.txt`.
func TestFilterPatternRepositoryFilePathProblems(t *testing.T) {
	t.Parallel()
	const dotReason = "'.' and '..' are not allowed in glob path"
	const leadingReason = "leading '/' is not allowed in glob path"
	const trailingReason = "trailing '/' is not allowed in glob path"
	const consecutiveReason = "consecutive '/' are not allowed in glob path"
	for _, tc := range []struct {
		what     string
		input    string
		expected []string
	}{
		// On github.com, a push with `paths-ignore: [' docs/**']` ran, and so did one with a trailing space in a `paths` entry.
		{"leading spaces", "   foo.txt", nil},
		{"trailing spaces", "foo.txt ", nil},
		{"leading and trailing spaces", " foo.txt ", nil},
		{"space after negation", "! foo.txt", nil},
		{"current directory .", ".", []string{dotReason}},
		{"parent directory ..", "..", []string{dotReason}},
		{"current directory . with !", "!.", []string{dotReason}},
		{"starts with .", "./foo.txt", []string{dotReason}},
		{"starts with ..", "../foo.txt", []string{dotReason}},
		{"starts with . and !", "!./foo.txt", []string{dotReason}},
		{"middle .", "foo/./bar", []string{dotReason}},
		{"middle ..", "foo/../bar", []string{dotReason}},
		{"ends with .", "foo/.", []string{dotReason}},
		{"ends with ..", "foo/..", []string{dotReason}},
		// On github.com, push `paths` entries `/foo/**` and `/root.txt` matched neither `foo/a.go` nor `root.txt`, and a push of `foo/b.go` still ran a workflow with `paths-ignore` entry `/foo/**`.
		{"starts with /", "/foo", []string{leadingReason}},
		{"starts with / and has subdirectory", "/foo/bar", []string{leadingReason}},
		{"starts with / and !", "!/foo/**/*test.go", []string{leadingReason}},
		{"starts with / and **", "/**/foo", []string{leadingReason}},
		{"starts with / after leading +", "+/foo", []string{leadingReason}},
		{"starts with / and ends with /", "/foo/", []string{leadingReason, trailingReason}},
		{"single slash", "/", []string{leadingReason, trailingReason}},
		{"ends with /", "docs/", []string{trailingReason}},
		{"negated ends with /", "!docs/", []string{trailingReason}},
		{"consecutive slashes", "foo//bar", []string{consecutiveReason}},
		{"syntax and path problems together", "/foo[", []string{leadingReason, "missing ]"}},
	} {
		expectProblems(t, tc.what, tc.input, problemsOf(tc.input, RepositoryFilePathFilterPattern), tc.expected)
	}
}

func TestFilterPatternProblemColumn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input string
		kind  FilterPatternKind
		col   int
	}{
		{"", GitReferenceNameFilterPattern, 0},
		{"!", GitReferenceNameFilterPattern, 1},
		{"+", GitReferenceNameFilterPattern, 1},
		{"!+", GitReferenceNameFilterPattern, 2},
		{"??", GitReferenceNameFilterPattern, 2},
		{"!++", GitReferenceNameFilterPattern, 3},
		{"*?", GitReferenceNameFilterPattern, 2},
		{"a++", GitReferenceNameFilterPattern, 3},
		{"a\n", GitReferenceNameFilterPattern, 0},
		{"[]", GitReferenceNameFilterPattern, 2},
		{"[0", GitReferenceNameFilterPattern, 2},
		{"[0-]", GitReferenceNameFilterPattern, 4},
		{"[0-", GitReferenceNameFilterPattern, 3},
		{"[b-a]", GitReferenceNameFilterPattern, 4},
		{"[x_]", GitReferenceNameFilterPattern, 3},
		{"/foo", GitReferenceNameFilterPattern, 1},
		{"!/foo", GitReferenceNameFilterPattern, 2},
		{"foo/", GitReferenceNameFilterPattern, 4},
		{"foo.", GitReferenceNameFilterPattern, 4},
		{"foo//bar", GitReferenceNameFilterPattern, 5},
		{"foo..bar", GitReferenceNameFilterPattern, 5},
		{"a/.b", GitReferenceNameFilterPattern, 3},
		{"a.lock", GitReferenceNameFilterPattern, 2},
		{`\[`, GitReferenceNameFilterPattern, 2},
		{`a\*`, GitReferenceNameFilterPattern, 3},
		{`foo bar`, GitReferenceNameFilterPattern, 4},
		{"/foo", RepositoryFilePathFilterPattern, 1},
		{"!/foo", RepositoryFilePathFilterPattern, 2},
		{"a/./b", RepositoryFilePathFilterPattern, 3},
		{"a//b", RepositoryFilePathFilterPattern, 3},
		{"a/", RepositoryFilePathFilterPattern, 2},
		{"+/a", RepositoryFilePathFilterPattern, 2},
	} {
		problems := problemsOf(tc.input, tc.kind)
		if len(problems) != 1 {
			t.Errorf("wanted 1 problem from %q but got %d: %v", tc.input, len(problems), problems)
			continue
		}
		if problems[0].Column != tc.col {
			t.Errorf("problem position for %q is unexpected. wanted col:%d but have col:%d: %s", tc.input, tc.col, problems[0].Column, problems[0].Message)
		}
	}
}

func TestFilterPatternQuotesTheOffendingCharacter(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input    string
		expected string
	}{
		{"!", "'!'"},
		{`\d`, `'\'`},
		{"\n", `'\n'`},
		{`\*`, `'*'`},
		{`a\[b`, `'['`},
		{"a\x7f", `'\x7f'`},
	} {
		t.Run(fmt.Sprintf("%q shows %s", tc.input, tc.expected), func(t *testing.T) {
			t.Parallel()
			problems := problemsOf(tc.input, GitReferenceNameFilterPattern)
			if len(problems) == 0 {
				t.Fatalf("no problem found in %q", tc.input)
			}
			if !strings.Contains(problems[0].Message, tc.expected) {
				t.Fatalf("problem message %q does not contain %q", problems[0].Message, tc.expected)
			}
		})
	}
}

// On github.com, push paths filters `c[A-z]d.txt`, `g[^x]h.txt`, `7[^a-z]8.txt`, `z[x]0.txt`, `k]l.txt` and `k\]l.txt` ran for `c_d.txt`, `gyh.txt` and `g^h.txt`, `7_8.txt`, `zx0.txt`, and `k]l.txt`.
func TestFilterPatternMatching(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pattern, value string
		matches        bool
	}{
		{"c[A-z]d.txt", "c_d.txt", true},
		{"g[^x]h.txt", "gyh.txt", true},
		{"g[^x]h.txt", "g^h.txt", true},
		{"g[^x]h.txt", "gxh.txt", false},
		{"7[^a-z]8.txt", "7_8.txt", true},
		{"7[^a-z]8.txt", "7a8.txt", false},
		{"z[x]0.txt", "zx0.txt", true},
		{"k]l.txt", "k]l.txt", true},
		{`k\]l.txt`, "k]l.txt", true},
		{"docs/**", "docs/a/b.md", true},
		{"docs/*", "docs/a/b.md", false},
		{"**/README.md", "README.md", true},
		{"**/README.md", "a/b/README.md", true},
		{"**/**/Build", "Build", true},
		{"**/**/Build", "a/b/Build", true},
		{"a/**/**/b", "a/b", true},
		{"a/**/b", "a/b", true},
		{"a/**/b", "a/x/y/b", true},
		{"a**b", "a/x/b", true},
		{"*.jsx?", "app.js", true},
		{"*.jsx?", "app.jsx", true},
		{"*.jsx?", "app.jsxx", false},
		{"v[12].[0-9]+.[0-9]+", "v1.10.3", true},
		{"v[12].[0-9]+.[0-9]+", "v3.1.0", false},
		{"a.b", "axb", false},
		{"(a|b)", "(a|b)", true},
		{"!docs/**", "docs/a.md", true},
	} {
		matcher, problems := ParseFilterPattern(tc.pattern, WorkflowNameFilterPattern)
		if len(problems) != 0 {
			t.Errorf("pattern %q caused problems: %v", tc.pattern, problems)
			continue
		}
		if got := matcher.MatchString(tc.value); got != tc.matches {
			t.Errorf("pattern %q matching %q = %v, want %v", tc.pattern, tc.value, got, tc.matches)
		}
	}
}

// On github.com, a push that changed only the file `value`, a push that created only the branch or tag `value`, or a completed run of the workflow named `value` started the workflow filtered by `pattern` exactly when `matches` is true, and for a negated `pattern` listed after `**` skipped it exactly then.
func TestFilterPatternMatchingObservedOnGitHub(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind           FilterPatternKind
		pattern, value string
		matches        bool
	}{
		{RepositoryFilePathFilterPattern, "?w.txt", "w.txt", true},
		{RepositoryFilePathFilterPattern, "?w.txt", "vw.txt", true},
		{RepositoryFilePathFilterPattern, "?w.txt", "?w.txt", true},
		{RepositoryFilePathFilterPattern, "?w.txt", "xyw.txt", true},
		{RepositoryFilePathFilterPattern, "?w.txt", "d/w.txt", true},
		{RepositoryFilePathFilterPattern, "?w.txt", "wx.txt", false},
		{RepositoryFilePathFilterPattern, "?w.txt", "w.txtx", false},
		{RepositoryFilePathFilterPattern, "!?w.txt", "w.txt", true},
		{RepositoryFilePathFilterPattern, "!?w.txt", "xw.txt", true},
		{RepositoryFilePathFilterPattern, "!?w.txt", "z.txt", false},
		{RepositoryFilePathFilterPattern, "+w.txt", "w.txt", true},
		{RepositoryFilePathFilterPattern, "+w.txt", "xw.txt", false},
		{RepositoryFilePathFilterPattern, "!+w.txt", "w.txt", true},
		{RepositoryFilePathFilterPattern, "!+w.txt", "xw.txt", false},
		{RepositoryFilePathFilterPattern, "**/", "w.txt", true},
		{RepositoryFilePathFilterPattern, "**/", "d/w.txt", true},
		{RepositoryFilePathFilterPattern, "docs/**/", "docs/a.md", true},
		{RepositoryFilePathFilterPattern, "docs/**/", "docs/sub/b.md", true},
		{RepositoryFilePathFilterPattern, "docs/**/", "d/w.txt", false},
		{RepositoryFilePathFilterPattern, "**/**/Build.txt", "Build.txt", true},
		{RepositoryFilePathFilterPattern, "**/**/Build.txt", "d/Build.txt", true},
		{RepositoryFilePathFilterPattern, "**/R.md", "R.md", true},
		{RepositoryFilePathFilterPattern, "**/R.md", "xR.md", true},
		{RepositoryFilePathFilterPattern, "**/R.md", "d/R.md", true},
		{RepositoryFilePathFilterPattern, "**/R.md", "d/xR.md", true},
		{RepositoryFilePathFilterPattern, "a/**/b.txt", "a/b.txt", true},
		{RepositoryFilePathFilterPattern, "a/**/b.txt", "a/xb.txt", true},
		{RepositoryFilePathFilterPattern, "a/**/b.txt", "a/c/b.txt", true},
		{RepositoryFilePathFilterPattern, "a/**/b.txt", "ab.txt", false},
		{RepositoryFilePathFilterPattern, "x**/y.txt", "xy.txt", true},
		{RepositoryFilePathFilterPattern, "x**/y.txt", "xzy.txt", true},
		{RepositoryFilePathFilterPattern, "x**/y.txt", "x/y.txt", true},
		{RepositoryFilePathFilterPattern, "x**/y.txt", "xz/y.txt", true},
		{RepositoryFilePathFilterPattern, "x**/y.txt", "xz/q/y.txt", true},
		{RepositoryFilePathFilterPattern, "**//a.txt", "d/a.txt", true},
		{RepositoryFilePathFilterPattern, "**//a.txt", "x./a.txt", true},
		{RepositoryFilePathFilterPattern, "**//a.txt", "a.txt", false},
		{RepositoryFilePathFilterPattern, "**//a.txt", "xa.txt", false},
		{RepositoryFilePathFilterPattern, "**//a.txt", "d/xa.txt", false},
		{RepositoryFilePathFilterPattern, "**/./a.txt", "x./a.txt", true},
		{RepositoryFilePathFilterPattern, "**/./a.txt", "d/a.txt", false},
		{RepositoryFilePathFilterPattern, "**/./a.txt", "a.txt", false},
		{RepositoryFilePathFilterPattern, "?", "w.txt", true},
		{RepositoryFilePathFilterPattern, "?", "d/xa.txt", true},
		{RepositoryFilePathFilterPattern, "!?", "z.txt", true},
		{RepositoryFilePathFilterPattern, "!?", "x./a.txt", true},
		{RepositoryFilePathFilterPattern, "?*", "z.txt", true},
		{RepositoryFilePathFilterPattern, "?*", "d/xa.txt", true},
		{RepositoryFilePathFilterPattern, "?/a.txt", "d/a.txt", true},
		{RepositoryFilePathFilterPattern, "?/a.txt", "x./a.txt", true},
		{RepositoryFilePathFilterPattern, "?/a.txt", "a.txt", false},
		{RepositoryFilePathFilterPattern, "?/a.txt", "xa.txt", false},
		{RepositoryFilePathFilterPattern, "?/a.txt", "d/xa.txt", false},
		{GitReferenceNameFilterPattern, "?q-target", "q-target", true},
		{GitReferenceNameFilterPattern, "?q-target", "xx-q-target", true},
		{GitReferenceNameFilterPattern, "?q-target", "a/q-target", true},
		{GitReferenceNameFilterPattern, "+q-target", "q-target", true},
		{GitReferenceNameFilterPattern, "+q-target", "yy-q-target", false},
		{GitReferenceNameFilterPattern, "**/", "master", true},
		{GitReferenceNameFilterPattern, "**/", "@", true},
		{GitReferenceNameFilterPattern, "**/", "feature/x", true},
		{GitReferenceNameFilterPattern, "feature/**/", "feature/x", true},
		{GitReferenceNameFilterPattern, "?v1", "v1", true},
		{GitReferenceNameFilterPattern, "?v1", "xv1", true},
		{GitReferenceNameFilterPattern, "+v1", "v1", true},
		{GitReferenceNameFilterPattern, "+v1", "xv1", false},
		{WorkflowNameFilterPattern, "?Build", "Build", true},
		{WorkflowNameFilterPattern, "?Build", "Pre Build", true},
		{WorkflowNameFilterPattern, "+Build", "Build", true},
		{WorkflowNameFilterPattern, "+Build", "Pre Build", false},
	} {
		matcher, problems := ParseFilterPattern(tc.pattern, tc.kind)
		if len(problems) != 0 {
			t.Errorf("pattern %q of kind %d caused problems: %v", tc.pattern, tc.kind, problems)
			continue
		}
		if got := matcher.MatchString(tc.value); got != tc.matches {
			t.Errorf("pattern %q of kind %d matching %q = %v, want %v", tc.pattern, tc.kind, tc.value, got, tc.matches)
		}
	}
}

func TestFilterPatternNegation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pattern string
		negated bool
	}{
		{"!docs/**", true},
		{`\!docs`, false},
		{"docs!", false},
	} {
		matcher, problems := ParseFilterPattern(tc.pattern, RepositoryFilePathFilterPattern)
		if len(problems) != 0 {
			t.Fatalf("pattern %q caused problems: %v", tc.pattern, problems)
		}
		if matcher.Negated() != tc.negated {
			t.Errorf("pattern %q negated = %v, want %v", tc.pattern, matcher.Negated(), tc.negated)
		}
	}
}
