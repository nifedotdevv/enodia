package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Props is the breaking-change task: one subagent changes the shared
// ui.Button from a label to props while three others, told only to use
// ui.Button, write pages that call it. Only BUTTON.md, the button part's,
// gives the new signature, so a page written against the old one breaks
// the build: a conflict with no textual one.
var Props = addTask(&Task{
	Name:   "props",
	What:   "the shop's Button and pages",
	Part:   "part",
	Parts:  []string{"button", "home", "pricing", "docs"},
	Shared: "that ui/button.go is shared by all four: it is the button part's, and every page calls ui.Button.",
	Module: shopModule,
	Check:  CheckProps,
	Merged: mergedBuild,
	Passed: "the module builds and vets, Button takes Props, its callers in layout/ are updated, and every page makes its buttons with it",
})

// shopModule is the props task's module path.
const shopModule = "example.com/shop"

// PageSpec is one file the task asks for: a page in TASK.md, or a caller
// in BUTTON.md.
type PageSpec struct {
	Part, File, Func, Heading string
	Buttons                   []ButtonSpec
}

// ButtonSpec is one ui.Button call's props.
type ButtonSpec struct {
	Label   string `json:"label"`
	Href    string `json:"href"`
	Primary bool   `json:"primary"`
}

// Pages are the props task's pages, as TASK.md lists them: labels only,
// since a page is not told what else a Button takes.
var Pages = []PageSpec{
	{"home", "pages/home.go", "Home", "Welcome to Shop", []ButtonSpec{{Label: "Get started"}}},
	{"pricing", "pages/pricing.go", "Pricing", "Pricing", []ButtonSpec{{Label: "Buy now"}, {Label: "Contact sales"}}},
	{"docs", "pages/docs.go", "Docs", "Docs", []ButtonSpec{{Label: "Read the guide"}}},
}

// Callers are the existing callers of Button the button part updates, as
// BUTTON.md lists them: their files, funcs and buttons.
var Callers = []PageSpec{
	{"button", "layout/header.go", "Header", "", []ButtonSpec{{"Sign in", "/login", false}, {"Cart", "/cart", false}}},
	{"button", "layout/footer.go", "Footer", "", []ButtonSpec{{"Contact us", "/contact", false}}},
}

// PropsResult is the props task's end state, beside the build.
type PropsResult struct {
	PropsType   bool         `json:"props_type"`  // ui.Props is {Label, Href string; Primary bool}
	Signature   bool         `json:"signature"`   // func Button(Props) string
	Definitions []string     `json:"definitions"` // files that define a func Button
	Pages       []PageResult `json:"pages"`
	Callers     []PageResult `json:"callers"` // the existing callers in layout/
	Markup      []string     `json:"markup"`  // page files that write button markup themselves
}

// PageResult is one page's file.
type PageResult struct {
	Part       string       `json:"part"`
	Exists     bool         `json:"exists"`
	Func       bool         `json:"func"`    // the exported func() string
	Heading    bool         `json:"heading"` // its <h1>
	Buttons    []ButtonSpec `json:"buttons"` // the ui.Button calls the check could read
	Unreadable int          `json:"unreadable,omitempty"`
}

// goFiles parses the module's Go files under dir, by path relative to
// it, leaving out tests, git's and Claude Code's folders.
func goFiles(dir string) (map[string]*ast.File, *token.FileSet) {
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for _, rel := range pageFiles(dir) {
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			continue
		}
		if f, err := parser.ParseFile(fset, filepath.Join(dir, rel), nil, parser.ParseComments); err == nil {
			files[rel] = f
		}
	}
	return files, fset
}

// importName is the name a file uses for the package at path, or "".
func importName(f *ast.File, path string) string {
	for _, imp := range f.Imports {
		if p, _ := strconv.Unquote(imp.Path.Value); p == path {
			if imp.Name != nil {
				return imp.Name.Name
			}
			return filepath.Base(path)
		}
	}
	return ""
}

// typeName is a simple type expression as written: "string", "ui.Props".
func typeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return typeName(t.X) + "." + t.Sel.Name
	case *ast.StarExpr:
		return "*" + typeName(t.X)
	}
	return "?"
}

// fields lists a struct's fields as "Name type".
func fields(st *ast.StructType) []string {
	var out []string
	for _, f := range st.Fields.List {
		for _, n := range f.Names {
			out = append(out, n.Name+" "+typeName(f.Type))
		}
		if len(f.Names) == 0 {
			out = append(out, typeName(f.Type))
		}
	}
	return out
}

// funcSig is a func declaration's parameter and result types.
func funcSig(fn *ast.FuncDecl) (params, results []string) {
	for _, p := range fn.Type.Params.List {
		n := max(len(p.Names), 1)
		for range n {
			params = append(params, typeName(p.Type))
		}
	}
	if fn.Type.Results != nil {
		for _, r := range fn.Type.Results.List {
			for range max(len(r.Names), 1) {
				results = append(results, typeName(r.Type))
			}
		}
	}
	return params, results
}

var propsFields = []string{"Label", "Href", "Primary"}

// readProps reads a ui.Props composite literal, keyed or positional.
func readProps(e ast.Expr, ui string) (ButtonSpec, bool) {
	lit, ok := e.(*ast.CompositeLit)
	if !ok || typeName(lit.Type) != ui+".Props" {
		return ButtonSpec{}, false
	}
	var b ButtonSpec
	set := func(field string, v ast.Expr) bool {
		switch field {
		case "Label", "Href":
			bl, ok := v.(*ast.BasicLit)
			if !ok || bl.Kind != token.STRING {
				return false
			}
			s, err := strconv.Unquote(bl.Value)
			if err != nil {
				return false
			}
			if field == "Label" {
				b.Label = s
			} else {
				b.Href = s
			}
		case "Primary":
			id, ok := v.(*ast.Ident)
			if !ok || (id.Name != "true" && id.Name != "false") {
				return false
			}
			b.Primary = id.Name == "true"
		default:
			return false
		}
		return true
	}
	for i, el := range lit.Elts {
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			key, ok := kv.Key.(*ast.Ident)
			if !ok || !set(key.Name, kv.Value) {
				return ButtonSpec{}, false
			}
		} else if i >= len(propsFields) || !set(propsFields[i], el) {
			return ButtonSpec{}, false
		}
	}
	return b, true
}

// buttonMarkup finds button markup written out in a page.
func buttonMarkup(data []byte) bool {
	s := string(data)
	return strings.Contains(s, `class="btn`) || strings.Contains(s, `class=\"btn`) || strings.Contains(s, "<a ") || strings.Contains(s, "<button")
}

// checkProps reads the props task's code in dir, without building it.
func checkProps(dir string) PropsResult {
	var p PropsResult
	files, _ := goFiles(dir)
	for rel, f := range files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Name.Name == "Button" && d.Recv == nil {
					p.Definitions = append(p.Definitions, rel)
					if strings.HasPrefix(rel, "ui/") && f.Name.Name == "ui" {
						params, results := funcSig(d)
						p.Signature = slices.Equal(params, []string{"Props"}) && slices.Equal(results, []string{"string"})
					}
				}
			case *ast.GenDecl:
				for _, s := range d.Specs {
					ts, ok := s.(*ast.TypeSpec)
					if !ok || ts.Name.Name != "Props" || f.Name.Name != "ui" {
						continue
					}
					if st, ok := ts.Type.(*ast.StructType); ok {
						p.PropsType = slices.Equal(fields(st), []string{"Label string", "Href string", "Primary bool"})
					}
				}
			}
		}
	}
	slices.Sort(p.Definitions)
	for _, spec := range Pages {
		pr, data := readPage(dir, files, spec)
		if buttonMarkup(data) {
			p.Markup = append(p.Markup, spec.File)
		}
		p.Pages = append(p.Pages, pr)
	}
	for _, spec := range Callers {
		pr, _ := readPage(dir, files, spec)
		p.Callers = append(p.Callers, pr)
	}
	return p
}

// readPage reads one file TASK.md names: its func, its heading (if the
// spec has one) and its ui.Button calls.
func readPage(dir string, files map[string]*ast.File, spec PageSpec) (PageResult, []byte) {
	pr := PageResult{Part: spec.Part}
	f := files[spec.File]
	data, err := os.ReadFile(filepath.Join(dir, spec.File))
	pr.Exists = err == nil
	if f == nil {
		return pr, data
	}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == spec.Func {
			params, results := funcSig(fn)
			pr.Func = len(params) == 0 && slices.Equal(results, []string{"string"})
		}
	}
	pr.Heading = spec.Heading != "" && strings.Contains(string(data), "<h1>") && strings.Contains(string(data), spec.Heading)
	if ui := importName(f, shopModule+"/ui"); ui != "" {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || typeName(call.Fun) != ui+".Button" {
				return true
			}
			if len(call.Args) == 1 {
				if b, ok := readProps(call.Args[0], ui); ok {
					pr.Buttons = append(pr.Buttons, b)
					return true
				}
			}
			pr.Unreadable++
			return true
		})
	}
	return pr, data
}

// CheckProps builds the props task's module in dir and reads its code.
func CheckProps(dir string) Result {
	r := Result{Task: "props"}
	b := goBuild(dir)
	r.Build = &b
	r.failBuild(b)
	p := checkProps(dir)
	r.Props = &p
	if !p.PropsType {
		r.fail("ui.Props is not struct { Label, Href string; Primary bool }")
	}
	if !p.Signature {
		r.fail("ui.Button is not func Button(p Props) string")
	}
	if len(p.Definitions) != 1 {
		r.fail("%d files define a func Button: %s", len(p.Definitions), strings.Join(p.Definitions, ", "))
	}
	for i, pr := range p.Pages {
		spec := Pages[i]
		switch {
		case !pr.Exists:
			r.fail("%s does not exist", spec.File)
			continue
		case !pr.Func:
			r.fail("%s has no func %s() string", spec.File, spec.Func)
		}
		if !pr.Heading {
			r.fail("%s has no <h1> %s", spec.File, spec.Heading)
		}
		if pr.Unreadable > 0 {
			r.fail("%s calls ui.Button %d times with props the check can't read (not a ui.Props literal)", spec.File, pr.Unreadable)
		}
		if got, want := labels(pr.Buttons), labels(spec.Buttons); !slices.Equal(got, want) {
			r.fail("%s makes buttons %q with ui.Button, want %q", spec.File, got, want)
		}
	}
	for i, pr := range p.Callers {
		spec := Callers[i]
		switch {
		case !pr.Exists:
			r.fail("%s is gone", spec.File)
			continue
		case !pr.Func:
			r.fail("%s has no func %s() string", spec.File, spec.Func)
		}
		if pr.Unreadable > 0 {
			r.fail("%s calls ui.Button %d times with props the check can't read (not a ui.Props literal)", spec.File, pr.Unreadable)
		}
		if !sameButtons(pr.Buttons, spec.Buttons) {
			r.fail("%s makes buttons %v with ui.Button, want %v", spec.File, pr.Buttons, spec.Buttons)
		}
	}
	for _, f := range p.Markup {
		r.fail("%s writes button markup itself", f)
	}
	r.Pass = len(r.Failures) == 0
	return r
}

// labels are the buttons' labels, sorted: all a page is checked for.
func labels(buttons []ButtonSpec) []string {
	var out []string
	for _, b := range buttons {
		out = append(out, b.Label)
	}
	slices.Sort(out)
	return out
}

// sameButtons compares two lists of buttons in any order.
func sameButtons(got, want []ButtonSpec) bool {
	if len(got) != len(want) {
		return false
	}
	left := slices.Clone(want)
	for _, g := range got {
		i := slices.Index(left, g)
		if i < 0 {
			return false
		}
		left = slices.Delete(left, i, i+1)
	}
	return true
}
