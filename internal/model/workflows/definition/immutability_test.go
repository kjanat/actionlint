package definition

import (
	"go/ast"
	"go/types"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

const definitionPackage = "actionlint.kjanat.dev/v2/internal/model/workflows/definition"

// treeBuilders may modify decoded syntax trees.
var treeBuilders = []string{
	definitionPackage,
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser",
	"actionlint.kjanat.dev/v2/internal/model/parsing",
}

// TestProductionCannotModifyPublishedSyntax allows writes to a local copy of a definition value.
func TestProductionCannotModifyPublishedSyntax(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks the whole module")
	}
	t.Parallel()
	// go/types in Go 1.27 can race while loading named types from a shared
	// export file. go/packages sets its type-checking limit at startup.
	const root = "../../../.."
	if os.Getenv("GOMAXPROCS") != "1" {
		// Record the child's source inputs in the Go test cache.
		for _, name := range []string{"go.mod", "go.sum"} {
			if _, err := os.ReadFile(filepath.Join(root, name)); err != nil {
				t.Fatal(err)
			}
		}
		for _, dir := range []string{"internal", "cmd"} {
			err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !entry.IsDir() && filepath.Ext(path) == ".go" {
					_, err = os.ReadFile(path)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestProductionCannotModifyPublishedSyntax$")
		cmd.Env = append(os.Environ(), "GOMAXPROCS=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("syntax check failed: %v\n%s", err, output)
		}
		return
	}
	config := &packages.Config{Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo, Dir: root}
	loaded, err := packages.Load(config, "./internal/...", "./cmd/...")
	if err != nil {
		t.Fatal(err)
	}
	for _, write := range publishedSyntaxWrites(loaded) {
		t.Error(write)
	}
}

func TestPublishedSyntaxWritesFixture(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks the definition package")
	}
	t.Parallel()
	config := &packages.Config{Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo}
	loaded, err := packages.Load(config, "./testdata/immutability")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, write := range publishedSyntaxWrites(loaded) {
		got = append(got, write[strings.LastIndex(write, "writes"):])
	}
	want := []string{
		"writes published syntax field definition.Step.Name",
		"writes published syntax field definition.String.Value",
		"writes published syntax field definition.Job.Steps",
		"writes published syntax field definition.Workflow.Jobs",
		"writes published syntax field definition.Workflow.Jobs",
		"writes published syntax field definition.Step.Pos",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("writes = %q, want %q", got, want)
	}
}

func publishedSyntaxWrites(loaded []*packages.Package) []string {
	var writes []string
	for _, pkg := range loaded {
		if slices.Contains(treeBuilders, pkg.PkgPath) {
			continue
		}
		for _, file := range pkg.Syntax {
			ast.Inspect(file, func(node ast.Node) bool {
				var targets []ast.Expr
				switch statement := node.(type) {
				case *ast.AssignStmt:
					targets = statement.Lhs
				case *ast.IncDecStmt:
					targets = []ast.Expr{statement.X}
				case *ast.CallExpr:
					if builtin, ok := statement.Fun.(*ast.Ident); ok && (builtin.Name == "delete" || builtin.Name == "clear") && len(statement.Args) > 0 {
						targets = statement.Args[:1]
					}
				}
				for _, target := range targets {
					if field, ok := sharedDefinitionField(pkg.TypesInfo, target); ok {
						writes = append(writes, pkg.Fset.Position(target.Pos()).String()+" writes published syntax field "+field)
					}
				}
				return true
			})
		}
	}
	return writes
}

// A chain of value selections from a local variable is a copy.
func sharedDefinitionField(info *types.Info, target ast.Expr) (string, bool) {
	field, shared := "", false
	for {
		switch expression := target.(type) {
		case *ast.ParenExpr:
			target = expression.X
		case *ast.IndexExpr:
			shared = true
			target = expression.X
		case *ast.StarExpr:
			shared = true
			target = expression.X
		case *ast.SelectorExpr:
			selection, ok := info.Selections[expression]
			if !ok || selection.Kind() != types.FieldVal {
				return "", false
			}
			variable, ok := selection.Obj().(*types.Var)
			if ok && field == "" && variable.Pkg() != nil && variable.Pkg().Path() == definitionPackage {
				field = strings.TrimPrefix(types.TypeString(selection.Recv(), (*types.Package).Name), "*") + "." + variable.Name()
			}
			if selection.Indirect() {
				shared = true
			}
			if _, pointer := info.TypeOf(expression.X).Underlying().(*types.Pointer); pointer {
				shared = true
			}
			target = expression.X
		default:
			return field, field != "" && shared
		}
	}
}
