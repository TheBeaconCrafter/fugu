package pufferpanel

import (
	"bytes"
	"flag"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The JSON and database field names of these packages are part of the PufferPanel v3 contract: API clients,
// the panel UI, remote nodes running upstream PufferPanel, server definitions/templates on disk and existing
// databases depend on them. This golden test records every struct field with its Go type and its json and
// gorm tags, so renaming a field, changing omitempty or a column shows up as a test failure.
// Regenerate after an intended, compatible (additive) change with:
//
//	go test . -run TestWireContractGolden -update-contract
var updateContract = flag.Bool("update-contract", false, "rewrite testdata/contract.golden")

const contractGolden = "testdata/contract.golden"

// contractPackages are the folders whose structs are (de)serialized over the API, the node protocol, the
// websocket, to disk or to the database.
var contractPackages = []string{
	".",
	"conditions",
	"models",
	"oauth2",
	"overview",
	"response",
	"scopes",
	"servers",
	"services",
	"web/api",
	"web/auth",
	"web/daemon",
	"web/oauth2",
}

func TestWireContractGolden(t *testing.T) {
	got := dumpContract(t)

	if *updateContract {
		if err := os.MkdirAll(filepath.Dir(contractGolden), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(contractGolden, []byte(got), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}

	want, err := os.ReadFile(contractGolden)
	if err != nil {
		t.Fatalf("reading %s (run with -update-contract to create it): %s", contractGolden, err)
	}
	if got == string(want) {
		return
	}

	wantLines := lineSet(string(want))
	gotLines := lineSet(got)
	for _, l := range sortedLines(wantLines) {
		if !gotLines[l] {
			t.Errorf("field removed or changed: %s", l)
		}
	}
	for _, l := range sortedLines(gotLines) {
		if !wantLines[l] {
			t.Errorf("field added: %s", l)
		}
	}
	t.Log("if the change is intended and keeps the PufferPanel v3 format compatible, run with -update-contract")
}

func dumpContract(t *testing.T) string {
	t.Helper()
	var lines []string
	fset := token.NewFileSet()

	for _, dir := range contractPackages {
		pkgs, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool {
			return !strings.HasSuffix(fi.Name(), "_test.go")
		}, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, pkg := range pkgs {
			for _, file := range pkg.Files {
				for _, decl := range file.Decls {
					gen, ok := decl.(*ast.GenDecl)
					if !ok || gen.Tok != token.TYPE {
						continue
					}
					for _, spec := range gen.Specs {
						ts := spec.(*ast.TypeSpec)
						st, ok := ts.Type.(*ast.StructType)
						if !ok {
							continue
						}
						for _, field := range st.Fields.List {
							typ := exprString(t, fset, field.Type)
							tags := contractTags(field)
							names := []string{"(embedded)"}
							if len(field.Names) > 0 {
								names = names[:0]
								for _, n := range field.Names {
									//unexported fields are never marshalled to JSON or stored by gorm
									if n.IsExported() {
										names = append(names, n.Name)
									}
								}
							}
							for _, n := range names {
								lines = append(lines, dir+" "+ts.Name.Name+"."+n+" "+typ+tags)
							}
						}
					}
				}
			}
		}
	}

	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

func contractTags(field *ast.Field) string {
	if field.Tag == nil {
		return ""
	}
	raw, err := strconv.Unquote(field.Tag.Value)
	if err != nil {
		return " " + field.Tag.Value
	}
	tag := reflect.StructTag(raw)
	var res string
	for _, key := range []string{"json", "gorm", "yaml", "form"} {
		if v, ok := tag.Lookup(key); ok {
			res += " " + key + ":" + strconv.Quote(v)
		}
	}
	return res
}

func exprString(t *testing.T, fset *token.FileSet, e ast.Expr) string {
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, e); err != nil {
		t.Fatal(err)
	}
	//inline struct types span multiple lines
	return strings.Join(strings.Fields(buf.String()), " ")
}

func lineSet(s string) map[string]bool {
	res := make(map[string]bool)
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		res[l] = true
	}
	return res
}

func sortedLines(m map[string]bool) []string {
	res := make([]string, 0, len(m))
	for k := range m {
		res = append(res, k)
	}
	sort.Strings(res)
	return res
}
