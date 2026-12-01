package actions_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

// ActionRunner checks repository actions against their declared inputs and container built-ins.
// https://github.com/actions/runner/blob/a5af204a857807848fd3e6c2a52da83ede3095d9/src/Runner.Worker/ActionRunner.cs#L198-L235
func TestContainerActionInputContracts(t *testing.T) {
	t.Parallel()
	const commit = "8bcd8e1af3c095561f1043123848fc8b2db0f189"
	const remoteSpec = "example/container@" + commit
	const metadata = "name: example\ndescription: example\ninputs:\n  token: {description: credential, required: true}\nruns: {using: docker, image: 'docker://alpine:3'}\n"
	ref, err := actions.ParseReference("github.com", remoteSpec)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := actions.NewIdentity(ref.Host(), ref.Repository(), repository.ID{}, commit, "")
	if err != nil {
		t.Fatal(err)
	}
	selection, err := actions.NewReferenceSelection(ref, identity, commit, actions.ObjectRoute(), "fixture")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := actions.NewManifest(selection, []byte(metadata))
	if err != nil {
		t.Fatal(err)
	}
	dockerfile, err := actions.DockerfileOnly(selection)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, spec, file, content string
		remote                    actions.Manifest
		unknown, required         bool
	}{
		{"workspace manifest", "./container", "action.yaml", metadata, actions.Manifest{}, true, true},
		{"self repository manifest", "$/container", "action.yml", metadata, actions.Manifest{}, true, true},
		{"workspace Dockerfile", "./container", "Dockerfile", "FROM scratch", actions.Manifest{}, true, false},
		{"self repository dockerfile", "$/container", "dockerfile", "FROM scratch", actions.Manifest{}, true, false},
		{"remote manifest", remoteSpec, "", "", manifest, true, true},
		{"remote Dockerfile", remoteSpec, "", "", dockerfile, true, false},
		{"unfetched remote", remoteSpec, "", "", actions.Manifest{}, false, false},
		{"direct image", "docker://alpine:3", "", "", actions.Manifest{}, false, false},
	} {
		for _, nested := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/nested=%t", test.name, nested), func(t *testing.T) {
				t.Parallel()
				root, _ := testutil.ExecutableFixture(t, "shellcheck", "ruff")
				if test.file != "" {
					fixturefiles.Write(t, root, "container/"+test.file, test.content)
				}
				step := "- uses: " + test.spec + "\n  with:\n    args: hello\n    EnTrYpOiNt: sh\n    extra: value"
				source := "on: push\njobs:\n  test:\n    runs-on: windows-latest\n    steps:\n      - uses: actions/checkout@v6\n"
				expectedSource := ".github/workflows/test.yml"
				indent := "      "
				firstLine := 7
				if nested {
					expectedSource = "outer/action.yml"
					indent = "    "
					firstLine = 6
					fixturefiles.Write(t, root, expectedSource, "name: outer\ndescription: outer\nruns:\n  using: composite\n  steps:\n"+indent+strings.ReplaceAll(step, "\n", "\n"+indent)+"\n")
					source += "      - uses: $/outer\n"
				} else {
					source += indent + strings.ReplaceAll(step, "\n", "\n"+indent) + "\n"
				}
				file := fixturefiles.Write(t, root, ".github/workflows/test.yml", source+"permissions: {}\n")
				result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root, RemoteActions: pinnedMetadataFixture{test.remote}}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{file}})
				if err != nil {
					t.Fatal(err)
				}
				unknown, required, runner := 0, 0, 0
				for _, d := range result.Diagnostics {
					switch d.Rule {
					case "container-runner":
						runner++
						if !strings.HasSuffix(filepath.ToSlash(d.Path), expectedSource) || d.Start.Line != firstLine || !strings.Contains(d.Message, test.spec) || !strings.Contains(d.Message, "requires a Linux runner") {
							t.Fatalf("incorrect runner diagnostic: %+v", d)
						}
					case "unknown-input":
						unknown++
						if !strings.HasSuffix(filepath.ToSlash(d.Path), expectedSource) || d.Start.Line != firstLine+4 || d.Start.Column != len(indent)+5 || !strings.Contains(d.Message, `input "extra"`) || !strings.Contains(d.Message, `"args"`) || !strings.Contains(d.Message, `"entrypoint"`) || strings.Contains(d.Message, `"token"`) != test.required {
							t.Fatalf("incorrect unknown input: %+v", d)
						}
					case "required-input":
						required++
						if d.Start.Line != firstLine || !strings.Contains(d.Message, `missing input "token"`) {
							t.Fatalf("incorrect required input: %+v", d)
						}
					}
				}
				if wantRunner := test.unknown || test.spec == "docker://alpine:3"; (runner == 1) != wantRunner || runner > 1 {
					t.Fatalf("container-runner count = %d: %+v", runner, result.Diagnostics)
				}
				if (unknown == 1) != test.unknown || (required == 1) != test.required || unknown > 1 || required > 1 {
					t.Fatalf("unknown=%d required=%d: %+v", unknown, required, result.Diagnostics)
				}
			})
		}
	}
}
