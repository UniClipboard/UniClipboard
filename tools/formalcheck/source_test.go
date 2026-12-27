package main

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Type-check snippets independently of production packages. Even an invalid
// Go test declaration is a valid function that the compiler may accept.
func fixtureDeclarations(t *testing.T, src string) map[string]*declaration {
	t.Helper()
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "fixture.go", "package fixture\n"+src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	config := types.Config{Importer: importer.Default()}
	if _, err = config.Check("example.org/fixture", fs, []*ast.File{f}, info); err != nil {
		t.Fatal(err)
	}
	p := &packages.Package{Fset: fs, TypesInfo: info}
	out := map[string]*declaration{}
	for _, n := range f.Decls {
		fn, ok := n.(*ast.FuncDecl)
		if !ok {
			continue
		}
		d, err := describe("fixture.go", fn, p, false)
		if err != nil {
			t.Fatal(err)
		}
		out[d.Symbol] = d
	}
	return out
}

func TestReceiverAndImplementation(t *testing.T) {
	refs := fixtureDeclarations(t, `
 type Store struct{}
 type Other struct{}
 func (*Store) Save() {}
 func (Other) Save() {}
 // func Missing() {}
 const text = "func Missing() {}"
 `)
	idx := sourceIndex{byName: map[string][]*declaration{"fixture.go#Save": {refs["(*Store).Save"], refs["Other.Save"]}}}
	for _, name := range []string{"(*Store).Save", "Other.Save"} {
		if d, issue := idx.implementation("fixture.go#" + name); issue != "" || d != refs[name] {
			t.Fatal(name, issue)
		}
	}
	for _, name := range []string{"Missing", "Save", "Store.Save", "(*Other).Save"} {
		if _, issue := idx.implementation("fixture.go#" + name); issue == "" {
			t.Fatal(name)
		}
	}
}

func TestRegressionSignatureAndSubtest(t *testing.T) {
	refs := fixtureDeclarations(t, `
 import tt "testing"
 type T struct{}
 type Alias = tt.T
 func TestValid(t *Alias){
  t.Run("direct",func(t *tt.T){})
  for _,mode:=range []string{"before","after"}{t.Run(mode,func(t *tt.T){})}
 }
 func TestFake(t *T){}
 func TestReturn(t *tt.T)int{return 0}
 func TestExtra(t,u *tt.T){}
 func TestGeneric[X any](t *tt.T){}
 func Testbad(t *tt.T){}
 func TestVariadic(t ...*tt.T){}
 func TestValue(t tt.T){}
 func (T) TestMethod(t *tt.T){}
 `)
	for name, d := range refs {
		if testSignature(d) != (name == "TestValid") {
			t.Error(name)
		}
	}
	idx := sourceIndex{byName: map[string][]*declaration{testKey("p", "TestValid", false): {refs["TestValid"]}}}
	for _, child := range []string{"direct", "before", "after", "removed"} {
		_, issue := idx.test([]string{"./p", "TestValid/" + child})
		if (issue == "") != (child != "removed") {
			t.Error(child, issue)
		}
	}
}

func TestTypedCallAndOrder(t *testing.T) {
	const prefix = `
 type Store struct{}
 type Wrong struct{}
 func (Store) Save() {}
 func (Wrong) Save() {}
 func send(kind string){}
 func review(s Store,b bool){`
	rule := CallRule{From: "review", To: "Store.Save", Before: "send", FirstArg: "final"}
	for body, want := range map[string]string{
		`send("vote");s.Save();if b{send("final")}`:  "MATCH",
		`if b{s.Save()}else{return};send("final")`:   "MATCH",
		`if b{s.Save()};send("final")`:               "CALL_ORDER",
		`send("final");s.Save()`:                     "CALL_ORDER",
		`if b{send("final")};s.Save();send("final")`: "CALL_ORDER",
		`s.Save();send("echo")`:                      "MISSING_GUARDED_CALL",
		`Wrong{}.Save();send("final")`:               "MISSING_CALL",
		`defer s.Save();send("final")`:               "MISSING_CALL",
		`go s.Save();send("final")`:                  "MISSING_CALL",
		`_ = func(){s.Save()};send("final")`:         "MISSING_CALL",
		`_ = "s.Save()";send("final")`:               "MISSING_CALL",
	} {
		refs := fixtureDeclarations(t, prefix+body+"}")
		if got := rule.check(refs); got.Status != want {
			t.Errorf("%s: %s, want %s", body, got.Status, want)
		}
	}
}

func TestDeclarationBaseline(t *testing.T) {
	declarationOf := func(src string) Declaration { return fixtureDeclarations(t, src)["send"].Declaration }
	original := declarationOf("func send() { println(1) }")
	old := Assessment{Declarations: map[string]Declaration{"ref": original}}
	for src, want := range map[string]string{
		"// comment\nfunc send(){\n// body\nprintln(1)\n}": "",
		"func send(){println(2)}":                          "declaration changed ref",
		"func send(x int){println(1)}":                     "signature changed ref",
	} {
		a := Assessment{Declarations: map[string]Declaration{"ref": declarationOf(src)}}
		a.compareSource(old)
		if want == "" && len(a.Gaps) > 0 || want != "" && !slices.Contains(a.Gaps, want) {
			t.Error(src, a.Gaps)
		}
	}
}
