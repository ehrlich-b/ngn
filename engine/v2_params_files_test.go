package engine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// v2ParamDecls returns name -> value source for every package-level var or const in a parameter file.
func v2ParamDecls(t *testing.T, f *ast.File, tok token.Token) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != tok {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			if len(vs.Values) == 0 {
				continue // v2FrozenOptions in the variable file
			}
			if len(vs.Names) != 1 || len(vs.Values) != 1 {
				t.Fatalf("%v: one name and one value per line", vs.Names)
			}
			name := vs.Names[0].Name
			if name == "v2FrozenOptions" {
				continue
			}
			switch v := vs.Values[0].(type) {
			case *ast.BasicLit:
				out[name] = v.Value
			case *ast.UnaryExpr:
				out[name] = v.Op.String() + v.X.(*ast.BasicLit).Value
			default:
				t.Fatalf("%s: not a literal", name)
			}
		}
	}
	return out
}

func TestV2ParamsFilesAgree(t *testing.T) {
	parse := func(name string) *ast.File {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	varFile, constFile := parse("v2_params_var.go"), parse("v2_params_const.go")
	vars, consts := v2ParamDecls(t, varFile, token.VAR), v2ParamDecls(t, constFile, token.CONST)
	if len(vars) < 150 || len(vars) != len(consts) {
		t.Fatalf("%d variables, %d constants", len(vars), len(consts))
	}
	for name, value := range vars {
		if consts[name] != value {
			t.Errorf("%s: variable %s, constant %q", name, value, consts[name])
		}
	}

	// Every registered option must be in the frozen list of the constant build, and no other.
	registered := map[string]bool{}
	ast.Inspect(varFile, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Value); err == nil && strings.HasPrefix(s, "V2_") {
				registered[s] = true
			}
		}
		return true
	})
	frozen := map[string]bool{}
	ast.Inspect(constFile, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			s, err := strconv.Unquote(lit.Value)
			if err != nil || frozen[s] {
				t.Fatalf("frozen list entry %s", lit.Value)
			}
			frozen[s] = true
		}
		return true
	})
	for name := range registered {
		if !frozen[name] {
			t.Errorf("%s is tunable but not in v2FrozenOptions", name)
		}
	}
	if len(registered) != len(frozen) {
		t.Errorf("%d registered options, %d frozen", len(registered), len(frozen))
	}
	// The ledger of accepted defaults cannot reach a constant.
	for name := range acceptedOptionDefaults {
		if strings.HasPrefix(name, "V2_") {
			t.Errorf("accepted default %s would be ignored by the release build", name)
		}
	}
	t.Logf("%d parameters and %d options agree", len(vars), len(frozen))
}
