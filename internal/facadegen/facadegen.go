// Package facadegen generates the root package facade (neta.go): a type alias,
// re-exported value or forwarding function for every exported identifier of
// internal/gofirst, keeping each identifier's doc comment.
package facadegen

import (
	"bytes"
	_ "embed"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/printer"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
)

func src(fset *token.FileSet, n ast.Node) string {
	var b bytes.Buffer
	if err := printer.Fprint(&b, fset, n); err != nil {
		panic(err)
	}
	return b.String()
}

func doc(g *ast.CommentGroup) string {
	if g == nil {
		return ""
	}
	var b strings.Builder
	for _, c := range g.List {
		b.WriteString(c.Text + "\n")
	}
	return b.String()
}

type item struct {
	file, kind, name, text string
	pos                    token.Pos
}

// packageDoc is the root package documentation, emitted directly above the
// package clause of neta.go. Edit package_doc.txt, then run go generate ./...
//
//go:embed package_doc.txt
var packageDoc string

// Generate returns the formatted facade source for the package in implementationDir and
// the number of declarations it contains.
func Generate(implementationDir string) ([]byte, int, error) {
	fset := token.NewFileSet()
	files, err := filepath.Glob(filepath.Join(implementationDir, "*.go"))
	if err != nil {
		return nil, 0, err
	}
	var items []item
	imports := map[string]string{} // alias/name -> path, from forwarding signatures
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fset, f, nil, parser.ParseComments)
		if err != nil {
			return nil, 0, err
		}
		fileImports := map[string]string{}
		for _, im := range af.Imports {
			p := strings.Trim(im.Path.Value, `"`)
			n := filepath.Base(p)
			if im.Name != nil {
				n = im.Name.Name
			}
			fileImports[n] = p
		}
		base := filepath.Base(f)
		for _, d := range af.Decls {
			switch x := d.(type) {
			case *ast.FuncDecl:
				if x.Recv != nil || !x.Name.IsExported() {
					continue
				}
				if x.Type.TypeParams != nil {
					return nil, 0, fmt.Errorf("generic function %s needs a hand-written facade", x.Name.Name)
				}
				var params, args []string
				variadic := false
				i := 0
				for _, p := range x.Type.Params.List {
					t := src(fset, p.Type)
					if _, ok := p.Type.(*ast.Ellipsis); ok {
						variadic = true
					}
					names := p.Names
					if len(names) == 0 {
						names = []*ast.Ident{nil}
					}
					for _, n := range names {
						name := fmt.Sprintf("p%d", i)
						if n != nil && n.Name != "_" {
							name = n.Name
						}
						i++
						params = append(params, name+" "+t)
						args = append(args, name)
					}
				}
				ast.Inspect(x.Type, func(n ast.Node) bool {
					if s, ok := n.(*ast.SelectorExpr); ok {
						if id, ok := s.X.(*ast.Ident); ok {
							if p, ok := fileImports[id.Name]; ok {
								imports[id.Name] = p
							}
						}
					}
					return true
				})
				if variadic {
					args[len(args)-1] += "..."
				}
				results := ""
				if x.Type.Results != nil {
					results = src(fset, &ast.FuncType{Func: token.NoPos, Params: &ast.FieldList{}, Results: x.Type.Results})
					results = strings.TrimPrefix(results, "func()")
				}
				call := fmt.Sprintf("impl.%s(%s)", x.Name.Name, strings.Join(args, ", "))
				body := call
				if x.Type.Results != nil && len(x.Type.Results.List) > 0 {
					body = "return " + call
				}
				items = append(items, item{base, "func", x.Name.Name,
					fmt.Sprintf("%sfunc %s(%s)%s {\n\t%s\n}\n", doc(x.Doc), x.Name.Name, strings.Join(params, ", "), results, body), x.Pos()})
			case *ast.GenDecl:
				for _, s := range x.Specs {
					switch y := s.(type) {
					case *ast.TypeSpec:
						if !y.Name.IsExported() {
							continue
						}
						if y.TypeParams != nil {
							return nil, 0, fmt.Errorf("generic type %s needs a hand-written facade", y.Name.Name)
						}
						dc := y.Doc
						if dc == nil && len(x.Specs) == 1 {
							dc = x.Doc
						}
						items = append(items, item{base, "type", y.Name.Name,
							fmt.Sprintf("%stype %s = impl.%s\n", doc(dc), y.Name.Name, y.Name.Name), y.Pos()})
					case *ast.ValueSpec:
						dc := y.Doc
						if dc == nil && len(x.Specs) == 1 {
							dc = x.Doc
						}
						for _, n := range y.Names {
							if !n.IsExported() {
								continue
							}
							kw := "var"
							if x.Tok == token.CONST {
								kw = "const"
							}
							text := fmt.Sprintf("%s%s %s = impl.%s\n", doc(dc), kw, n.Name, n.Name)
							if y.Comment != nil {
								text = strings.TrimSuffix(text, "\n") + " " + strings.TrimSpace(doc(y.Comment)) + "\n"
							}
							items = append(items, item{base, kw, n.Name, text, n.Pos()})
						}
					}
				}
			}
		}
	}
	// Group by source file, keep source order inside each file.
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].file != items[j].file {
			return items[i].file < items[j].file
		}
		return items[i].pos < items[j].pos
	})
	var b strings.Builder
	b.WriteString("// Code generated by go run ./internal/facadegen/cmd/facadegen; DO NOT EDIT.\n\n")
	b.WriteString(packageDoc)
	b.WriteString("package neta\n\n//go:generate go run ./internal/facadegen/cmd/facadegen\n\nimport (\n")
	var ims []string
	for n, p := range imports {
		if filepath.Base(p) == n {
			ims = append(ims, fmt.Sprintf("\t%q", p))
		} else {
			ims = append(ims, fmt.Sprintf("\t%s %q", n, p))
		}
	}
	ims = append(ims, "\timpl \"github.com/majiddarvishan/neta-go/internal/gofirst\"")
	sort.Strings(ims)
	b.WriteString(strings.Join(ims, "\n") + "\n)\n")
	last := ""
	for _, it := range items {
		if it.file != last {
			fmt.Fprintf(&b, "\n// ---- %s ----\n\n", it.file)
			last = it.file
		}
		b.WriteString(it.text + "\n")
	}
	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return nil, 0, fmt.Errorf("format facade: %w", err)
	}
	return formatted, len(items), nil
}
