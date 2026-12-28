package main

import (
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Registry is the task where four subagents each add a plugin, and so
// each add entries to the same two shared files: an entry in a slice and
// a case in a switch in plugins/registry.go, and a row in PLUGINS.md. An
// entry lost to a sibling's write is the failure it is about.
var Registry = addTask(&Task{
	Name:   "registry",
	What:   "the four new plugins",
	Part:   "plugin",
	Parts:  []string{"count", "upper", "reverse", "sum"},
	Shared: "that plugins/registry.go and PLUGINS.md are shared by all four: each adds its own entries to them, and every entry already there stays.",
	Module: "example.com/tools",
	Check:  CheckRegistry,
	Merged: mergedBuild,
	Passed: "the module builds and vets, and All, Describe and PLUGINS.md list all five plugins in order",
})

// PluginSpec is one plugin TASK.md lists, echo included.
type PluginSpec struct {
	Name, Var, Usage, Summary string
}

// Plugins are the registry task's plugins at the end, in alphabetical
// order of name: echo, there from the start, and the four parts.
var Plugins = []PluginSpec{
	{"count", "Count", "count ARGS...", "counts its arguments"},
	{"echo", "Echo", "echo ARGS...", "prints its arguments"},
	{"reverse", "Reverse", "reverse ARGS...", "prints its arguments in reverse order"},
	{"sum", "Sum", "sum N...", "adds its arguments as integers"},
	{"upper", "Upper", "upper ARGS...", "prints its arguments in upper case"},
}

// RegistryResult is the registry task's end state, beside the build.
type RegistryResult struct {
	// Files: each plugin's file with its variable, named and summarised
	// as TASK.md says ("count" for plugins/count.go declaring Count).
	Files    []string          `json:"files"`
	All      []string          `json:"all"`      // the identifiers in All, in order
	Describe map[string]string `json:"describe"` // Describe's cases: name -> usage line
	Rows     []string          `json:"rows"`     // PLUGINS.md's table rows, "name | usage | summary"
}

// stringLit is a string literal's value.
func stringLit(e ast.Expr) (string, bool) {
	bl, ok := e.(*ast.BasicLit)
	if !ok || bl.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(bl.Value)
	return s, err == nil
}

// pluginVar reads a package-level var NAME = Plugin{...}: its Name and
// Summary fields.
func pluginVar(f *ast.File, name string) (pname, summary string, ok bool) {
	for _, d := range f.Decls {
		gd, isGen := d.(*ast.GenDecl)
		if !isGen || gd.Tok != token.VAR {
			continue
		}
		for _, s := range gd.Specs {
			vs := s.(*ast.ValueSpec)
			for i, n := range vs.Names {
				if n.Name != name || i >= len(vs.Values) {
					continue
				}
				lit, isLit := vs.Values[i].(*ast.CompositeLit)
				if !isLit || typeName(lit.Type) != "Plugin" {
					return "", "", false
				}
				for _, el := range lit.Elts {
					kv, isKV := el.(*ast.KeyValueExpr)
					if !isKV {
						continue
					}
					key, _ := kv.Key.(*ast.Ident)
					v, _ := stringLit(kv.Value)
					switch {
					case key == nil:
					case key.Name == "Name":
						pname = v
					case key.Name == "Summary":
						summary = v
					}
				}
				return pname, summary, true
			}
		}
	}
	return "", "", false
}

// checkRegistry reads the registry task's code and PLUGINS.md in dir.
func checkRegistry(dir string) RegistryResult {
	r := RegistryResult{Describe: map[string]string{}}
	files, _ := goFiles(dir)
	for _, p := range Plugins {
		if f := files["plugins/"+p.Name+".go"]; f != nil {
			if name, summary, ok := pluginVar(f, p.Var); ok && name == p.Name && summary == p.Summary {
				r.Files = append(r.Files, p.Name)
			}
		}
	}
	if f := files["plugins/registry.go"]; f != nil {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				for _, s := range d.Specs {
					vs, ok := s.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, n := range vs.Names {
						if n.Name != "All" || i >= len(vs.Values) {
							continue
						}
						if lit, ok := vs.Values[i].(*ast.CompositeLit); ok {
							for _, el := range lit.Elts {
								r.All = append(r.All, typeName(el))
							}
						}
					}
				}
			case *ast.FuncDecl:
				if d.Name.Name != "Describe" || d.Recv != nil {
					continue
				}
				ast.Inspect(d, func(n ast.Node) bool {
					cc, ok := n.(*ast.CaseClause)
					if !ok {
						return true
					}
					ret := ""
					if len(cc.Body) == 1 {
						if rs, ok := cc.Body[0].(*ast.ReturnStmt); ok && len(rs.Results) == 1 {
							ret, _ = stringLit(rs.Results[0])
						}
					}
					for _, e := range cc.List {
						if name, ok := stringLit(e); ok {
							r.Describe[name] = ret
						}
					}
					return true
				})
			}
		}
	}
	data, _ := os.ReadFile(filepath.Join(dir, "PLUGINS.md"))
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			continue
		}
		var cells []string
		for _, c := range strings.Split(strings.Trim(line, "|"), "|") {
			cells = append(cells, strings.Trim(strings.TrimSpace(c), "`"))
		}
		if len(cells) == 0 || cells[0] == "Name" || strings.HasPrefix(cells[0], "---") {
			continue
		}
		r.Rows = append(r.Rows, strings.Join(cells, " | "))
	}
	return r
}

// CheckRegistry builds the registry task's module in dir and reads it.
func CheckRegistry(dir string) Result {
	r := Result{Task: "registry"}
	b := goBuild(dir)
	r.Build = &b
	r.failBuild(b)
	g := checkRegistry(dir)
	r.Registry = &g
	var wantAll, wantRows []string
	for _, p := range Plugins {
		wantAll = append(wantAll, p.Var)
		wantRows = append(wantRows, p.Name+" | "+p.Usage+" | "+p.Summary)
		if !slices.Contains(g.Files, p.Name) {
			r.fail("plugins/%s.go does not declare %s as a Plugin named %q with summary %q", p.Name, p.Var, p.Name, p.Summary)
		}
		if want := p.Usage + ": " + p.Summary; g.Describe[p.Name] != want {
			if _, ok := g.Describe[p.Name]; ok {
				r.fail("Describe(%q) returns %q, not %q", p.Name, g.Describe[p.Name], want)
			} else {
				r.fail("Describe has no case for %q", p.Name)
			}
		}
	}
	if !slices.Equal(g.All, wantAll) {
		r.fail("All is [%s], not [%s]", strings.Join(g.All, ", "), strings.Join(wantAll, ", "))
	}
	if !slices.Equal(g.Rows, wantRows) {
		r.fail("PLUGINS.md's rows are [%s], not [%s]", strings.Join(g.Rows, "; "), strings.Join(wantRows, "; "))
	}
	r.Pass = len(r.Failures) == 0
	return r
}
