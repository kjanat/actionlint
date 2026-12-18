package names

import "testing"

func TestPatternLineBreaks(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Build\nCI", "Build\rCI", "Build\r\nCI"} {
		if (Inventory{values: map[string]bool{name: true}, complete: true}).Missing(name) {
			t.Errorf("pattern %q misses the workflow of the same name", name)
		}
		if !(Inventory{values: map[string]bool{"Build": true}, complete: true}).Missing(name) {
			t.Errorf("pattern %q matches the workflow Build", name)
		}
		if !(Inventory{values: map[string]bool{name: true}, complete: true}).ExcludesAll([]string{name, "!" + name}) {
			t.Errorf("negated pattern %q keeps the workflow of the same name", name)
		}
	}
}

func TestMissingPattern(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pattern, name string
		missing       bool
	}{
		{"Build*", "Build CI", false},
		{"Build*", "Build", false},
		{"Build*", "build CI", true},
		{"Build*", "Build/CI", true},
		{"Build**", "Build/CI", false},
		{"Build/**/CI", "Build/CI", false},
		{"Build/**/CI", "Build/Linux/CI", false},
		{"**/CI", "CI", false},
		{"Builds?", "Build", false},
		{"Builds?", "Builds", false},
		{"Builds?", "Buildss", true},
		{"Builds+", "Buildss", false},
		{"Builds+", "Build", true},
		{"Build [CL]I", "Build CI", false},
		{"Build [0-9]+", "Build 123", false},
		{"Build [A-Z]+", "Build CI", false},
		{"Build [a-z]+", "Build ci", false},
		{"Build [0-9A-Za-z]+", "Build CI12x", false},
		{"Build [0-9]+", "Build x", true},
		{`Build C\+\+`, "Build C++", false},
		{`Build \*`, "Build *", false},
		{`Build \*`, "Build CI", true},
		{`Build \?`, "Build ?", false},
		{`Build \[CI]`, "Build [CI]", false},
		{`Build \]`, "Build ]", false},
		{`\[Build\]`, "[Build]", false},
		{`\[Build\]`, "Build", true},
		{`\!Build`, "!Build", false},
		{`\!Build`, "Build", true},
		{`Build\\CI`, `Build\CI`, false},
		{"Build (CI).{x}|^$!", "Build (CI).{x}|^$!", false},
		{"Build.1", "Buildx1", true},
		{"Build!", "Build!", false},
		{"!Missing*", "Build", false},
		{"Build [", "Build", false},
		{"Build [z-a]", "Build", false},
		{"Build [a-]", "Build", false},
		{"Build [-a]", "Build", false},
		{"Build [^x]", "Build", true},
		{"Build [^x]", "Build y", false},
		{"Build [A-z]", "Build _", false},
		{"Build [0-z]", "Build", false},
		{"Build [a-Z]", "Build", false},
		{"**/**/Build", "Build", false},
		{"Build++", "Build", false},
		{"?Build", "Build", false},
		{"?Build", "Pre Build", false},
		{"?Build", "Build CI", true},
		{"+Build", "Build", false},
		{"+Build", "Pre Build", true},
		{"Build/**/CI", "Build/xCI", false},
		{"", "Build", false},
		{"Build", "Build CI", true},
		{"Build*", "Pre Build CI", true},
	} {
		t.Run(tc.pattern+"/"+tc.name, func(t *testing.T) {
			t.Parallel()
			names := Inventory{values: map[string]bool{tc.name: true}, complete: true}
			if got := names.Missing(tc.pattern); got != tc.missing {
				t.Fatalf("Missing(%q) for %q = %v, want %v", tc.pattern, tc.name, got, tc.missing)
			}
		})
	}
	if (Inventory{values: map[string]bool{}, complete: false}).Missing("Missing") {
		t.Fatal("incomplete inventory reported a missing name")
	}
}

func TestExcludesAllPatterns(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		patterns []string
		names    []string
		want     bool
	}{
		{[]string{"Build*", "!Build docs"}, []string{"Build docs"}, true},
		{[]string{"Build*", "!Build docs"}, []string{"Build docs", "Build CI"}, false},
		{[]string{"Build*", "!Build docs", "!Build CI"}, []string{"Build docs", "Build CI"}, true},
		{[]string{"Build*", "!Build docs", "Build docs"}, []string{"Build docs"}, false},
		{[]string{"!Build docs", "Build*"}, []string{"Build docs"}, false},
		{[]string{`\!Build*`, `!\!Build docs`}, []string{"!Build docs"}, true},
		{[]string{"Build**", "!Build/**"}, []string{"Build/docs"}, true},
		{[]string{"Build*", "!build docs"}, []string{"Build docs"}, false},
		{[]string{"Build*", "!Build docs", "Build ["}, []string{"Build docs"}, false},
		{[]string{"Build*", "!Build docs", ""}, []string{"Build docs"}, false},
		{[]string{"!Build docs"}, []string{"Build docs"}, false},
		{[]string{"Missing*", "!Build docs"}, []string{"Build docs"}, false},
		{nil, []string{"Build docs"}, false},
		{[]string{"Build*", "!Build docs"}, nil, false},
	} {
		names := Inventory{complete: true, values: map[string]bool{}}
		for _, name := range tc.names {
			names.values[name] = true
		}
		if got := names.ExcludesAll(tc.patterns); got != tc.want {
			t.Errorf("%v against %v: got %v, want %v", tc.patterns, tc.names, got, tc.want)
		}
		names.complete = false
		if names.ExcludesAll(tc.patterns) {
			t.Errorf("incomplete inventory reported exclusions: %v", tc.patterns)
		}
	}
}
