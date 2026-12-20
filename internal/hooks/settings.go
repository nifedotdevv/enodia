package hooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// Enodia's entries in a Claude Code settings file.
//
// The file is edited as text, never decoded and encoded again: install
// inserts Enodia's matcher groups after the last item of each container,
// in the file's own indentation, and uninstall deletes exactly the bytes
// install inserted. So every other setting, its formatting and its key
// order stay as they are, and an uninstall after an install gives back
// the same bytes.

// HookArgs are the arguments every Enodia hook runs the binary with.
var HookArgs = []string{"hook", "claude-code"}

const (
	hookTimeout   = 1          // seconds; the hook gives up after 200 ms
	hookOnFailure = "continue" // Code Mode carries on too if the hook fails
)

// Entry is one hook Enodia installs: an event, and its matcher ("" for
// every call).
type Entry struct{ Event, Matcher string }

// Entries are the hooks `enodia install claude-code` adds.
var Entries = []Entry{
	{"PreToolUse", "Read|Edit|Write|NotebookEdit|Bash"}, // Bash: the files a read command reads (BashReads)
	{"PreToolUse", "mcp__enodia__.*"},                   // an MCP call starting: who makes it (the server is told only its tool use ID)
	{"SessionStart", ""},
	{"SubagentStart", ""},
	{"PostToolUse", "Agent|Edit|Write|NotebookEdit"}, // a launch, or an edit that ran: agent_event
	{"SubagentStop", ""},
	{"SessionEnd", ""},
}

// Installed is one of Enodia's hooks found in a settings file.
type Installed struct {
	Event, Matcher string
	Command        string
	Current        bool // exactly what this install writes, alone in its matcher group
}

// IsEnodiaHook reports whether a hook is one of Enodia's: a command hook
// running the enodia binary (or exe, the running binary) with
// HookArgs. A hook the user wrote another way is not Enodia's.
func IsEnodiaHook(typ, command string, args []string, exe string) bool {
	if typ != "command" || !slices.Equal(args, HookArgs) {
		return false
	}
	if exe != "" && command == exe {
		return true
	}
	base := filepath.Base(command)
	return base == "enodia" || base == "enodia.exe"
}

// wantHook is the hook object install writes, decoded.
func wantHook(exe string) map[string]any {
	return map[string]any{"type": "command", "command": exe, "args": []any{"hook", "claude-code"},
		"timeout": float64(hookTimeout), "onFailure": hookOnFailure}
}

// group is the matcher group install writes for one entry.
func group(e Entry, exe string) obj {
	h := obj{{"type", "command"}, {"command", exe}, {"args", []any{HookArgs[0], HookArgs[1]}},
		{"timeout", hookTimeout}, {"onFailure", hookOnFailure}}
	g := obj{}
	if e.Matcher != "" {
		g = append(g, kv{"matcher", e.Matcher})
	}
	return append(g, kv{"hooks", []any{h}})
}

// InstallSettings returns the settings file with Enodia's hooks, running
// exe, merged in. Empty data is a new file. A file that already holds
// exactly these hooks comes back unchanged; one with other Enodia hooks
// (an older install, another binary) has them replaced.
func InstallSettings(data []byte, exe string) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return []byte(render(obj{{"hooks", hooksObject(exe)}}, 0, defaultStyle) + "\n"), nil
	}
	found, err := FindInstalled(data, exe)
	if err != nil {
		return nil, err
	}
	if upToDate(found, exe) {
		return data, nil
	}
	if data, _, err = UninstallSettings(data, exe); err != nil {
		return nil, err
	}
	for _, e := range Entries {
		root, st, err := parseSettings(data)
		if err != nil {
			return nil, err
		}
		hi := root.member("hooks")
		if hi < 0 {
			return st.apply(data, st.insertMember(data, root, 0, "hooks", hooksObject(exe))), nil
		}
		h := root.kids[hi]
		if h.kind != '{' {
			return nil, errors.New(`"hooks" is not an object`)
		}
		var ed edit
		if ei := h.member(e.Event); ei < 0 {
			ed = st.insertMember(data, h, 1, e.Event, []any{group(e, exe)})
		} else if arr := h.kids[ei]; arr.kind != '[' {
			return nil, fmt.Errorf(`"hooks.%s" is not an array`, e.Event)
		} else {
			ed = st.insert(data, arr, 2, render(group(e, exe), 3, st))
		}
		data = st.apply(data, ed)
	}
	return data, nil
}

// hooksObject is a new "hooks" object with every entry: one key per
// event, its groups in Entries order.
func hooksObject(exe string) obj {
	hooks := obj{}
	for _, e := range Entries {
		i := slices.IndexFunc(hooks, func(m kv) bool { return m.k == e.Event })
		if i < 0 {
			hooks = append(hooks, kv{e.Event, []any{group(e, exe)}})
			continue
		}
		hooks[i].v = append(hooks[i].v.([]any), group(e, exe))
	}
	return hooks
}

// upToDate reports whether found is exactly what InstallSettings writes.
func upToDate(found []Installed, exe string) bool {
	if len(found) != len(Entries) {
		return false
	}
	for _, e := range Entries {
		if !slices.ContainsFunc(found, func(f Installed) bool {
			return f.Current && f.Event == e.Event && f.Matcher == e.Matcher && f.Command == exe
		}) {
			return false
		}
	}
	return true
}

// UninstallSettings returns the settings file without Enodia's hooks and
// how many it removed. A matcher group left with no hook goes, and so do
// an event, the "hooks" object and every key that emptied this way, so
// the bytes install added are removed exactly. A file that held nothing
// else comes back as "{}" (see IsEmptyObject).
func UninstallSettings(data []byte, exe string) ([]byte, int, error) {
	removed := 0
	touched := map[string]bool{} // events Enodia's hooks were removed from
	for range 10000 {
		root, st, err := parseSettings(data)
		if err != nil {
			return nil, 0, err
		}
		hi := root.member("hooks")
		if hi < 0 || root.kids[hi].kind != '{' {
			return data, removed, nil
		}
		h := root.kids[hi]
		ed, n, ok := nextRemoval(data, h, exe, touched)
		if !ok {
			if len(h.kids) == 0 && len(touched) > 0 {
				ed, ok = removeChild(root, hi), true
			}
		}
		if !ok {
			return data, removed, nil
		}
		removed += n
		data = st.apply(data, ed)
	}
	return nil, 0, errors.New("settings file too deeply nested")
}

// nextRemoval finds the next edit that removes an Enodia hook, its
// emptied matcher group or its emptied event, and how many hooks it
// removes.
func nextRemoval(data []byte, h *jnode, exe string, touched map[string]bool) (edit, int, bool) {
	for ei, ev := range h.kids {
		name := h.keys[ei]
		if ev.kind != '[' {
			continue
		}
		if len(ev.kids) == 0 && touched[name] {
			return removeChild(h, ei), 0, true
		}
		for gi, g := range ev.kids {
			ha := g.hooksArray()
			if ha == nil {
				continue
			}
			var ours []int
			for i, hk := range ha.kids {
				if isEnodia(data, hk, exe) {
					ours = append(ours, i)
				}
			}
			if len(ours) == 0 {
				continue
			}
			touched[name] = true
			if len(ours) == len(ha.kids) {
				return removeChild(ev, gi), len(ours), true
			}
			return removeChild(ha, ours[0]), 1, true
		}
	}
	return edit{}, 0, false
}

// FindInstalled lists Enodia's hooks in a settings file.
func FindInstalled(data []byte, exe string) ([]Installed, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	root, _, err := parseSettings(data)
	if err != nil {
		return nil, err
	}
	hi := root.member("hooks")
	if hi < 0 {
		return nil, nil
	}
	h := root.kids[hi]
	if h.kind != '{' {
		return nil, errors.New(`"hooks" is not an object`)
	}
	var out []Installed
	for ei, ev := range h.kids {
		if ev.kind != '[' {
			continue
		}
		for _, g := range ev.kids {
			ha := g.hooksArray()
			if ha == nil {
				continue
			}
			var meta struct {
				Matcher string `json:"matcher"`
			}
			json.Unmarshal(data[g.start:g.end], &meta)
			var gm map[string]any
			json.Unmarshal(data[g.start:g.end], &gm)
			for _, hk := range ha.kids {
				var raw map[string]any
				if json.Unmarshal(data[hk.start:hk.end], &raw) != nil || !isEnodia(data, hk, exe) {
					continue
				}
				cmd, _ := raw["command"].(string)
				wantKeys := 1
				if meta.Matcher != "" {
					wantKeys = 2
				}
				out = append(out, Installed{Event: h.keys[ei], Matcher: meta.Matcher, Command: cmd,
					Current: len(ha.kids) == 1 && len(gm) == wantKeys && reflect.DeepEqual(raw, wantHook(cmd))})
			}
		}
	}
	return out, nil
}

// isEnodia reports whether the hook object at n is one of Enodia's.
func isEnodia(data []byte, n *jnode, exe string) bool {
	if n.kind != '{' {
		return false
	}
	var h struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if json.Unmarshal(data[n.start:n.end], &h) != nil {
		return false
	}
	return IsEnodiaHook(h.Type, h.Command, h.Args, exe)
}

// IsEmptyObject reports whether data is a JSON object with no keys: what
// UninstallSettings leaves of a file that held only Enodia's hooks.
func IsEmptyObject(data []byte) bool {
	root, _, err := parseSettings(data)
	return err == nil && len(root.kids) == 0
}

// A JSON value in the file, with where it starts and ends.
type jnode struct {
	kind       byte // '{', '[' or 'v' (a string, number, true, false or null)
	start, end int  // the value's bytes: data[start:end]
	keys       []string
	keyAt      []int // where each member's key starts (objects)
	keyEnd     []int // where each member's key ends (objects)
	kids       []*jnode
}

// member returns the index of the object member named key, or -1.
func (n *jnode) member(key string) int {
	if n.kind != '{' {
		return -1
	}
	return slices.Index(n.keys, key)
}

// hooksArray returns a matcher group's "hooks" array, or nil.
func (n *jnode) hooksArray() *jnode {
	if i := n.member("hooks"); i >= 0 && n.kids[i].kind == '[' {
		return n.kids[i]
	}
	return nil
}

// childStart is where child i starts: its key for an object member.
func (n *jnode) childStart(i int) int {
	if n.kind == '{' {
		return n.keyAt[i]
	}
	return n.kids[i].start
}

// parseSettings parses a settings file: valid JSON whose top level is an
// object.
func parseSettings(data []byte) (*jnode, style, error) {
	if !json.Valid(data) {
		return nil, style{}, errors.New("the settings file is not valid JSON")
	}
	p := &parser{b: data}
	root, err := p.value()
	if err != nil {
		return nil, style{}, err
	}
	if root.kind != '{' {
		return nil, style{}, errors.New("the settings file is not a JSON object")
	}
	return root, detectStyle(data, root), nil
}

type parser struct {
	b []byte
	i int
}

func (p *parser) ws() {
	for p.i < len(p.b) && strings.IndexByte(" \t\r\n", p.b[p.i]) >= 0 {
		p.i++
	}
}

// value parses one value. The input has passed json.Valid, so errors are
// only a guard.
func (p *parser) value() (*jnode, error) {
	p.ws()
	if p.i >= len(p.b) {
		return nil, errors.New("unexpected end of JSON")
	}
	n := &jnode{kind: 'v', start: p.i}
	switch p.b[p.i] {
	case '{', '[':
		n.kind = p.b[p.i]
		closer := byte('}')
		if n.kind == '[' {
			closer = ']'
		}
		p.i++
		p.ws()
		if p.i < len(p.b) && p.b[p.i] == closer {
			p.i++
			n.end = p.i
			return n, nil
		}
		for {
			p.ws()
			if n.kind == '{' {
				keyAt := p.i
				key, err := p.str()
				if err != nil {
					return nil, err
				}
				n.keys, n.keyAt, n.keyEnd = append(n.keys, key), append(n.keyAt, keyAt), append(n.keyEnd, p.i)
				p.ws()
				if p.i >= len(p.b) || p.b[p.i] != ':' {
					return nil, errors.New("expected ':'")
				}
				p.i++
			}
			kid, err := p.value()
			if err != nil {
				return nil, err
			}
			n.kids = append(n.kids, kid)
			p.ws()
			if p.i >= len(p.b) {
				return nil, errors.New("unexpected end of JSON")
			}
			if p.b[p.i] == closer {
				p.i++
				break
			}
			if p.b[p.i] != ',' {
				return nil, errors.New("expected ','")
			}
			p.i++
		}
	case '"':
		if _, err := p.str(); err != nil {
			return nil, err
		}
	default:
		for p.i < len(p.b) && strings.IndexByte(",]} \t\r\n", p.b[p.i]) < 0 {
			p.i++
		}
	}
	n.end = p.i
	return n, nil
}

func (p *parser) str() (string, error) {
	start := p.i
	if p.i >= len(p.b) || p.b[p.i] != '"' {
		return "", errors.New("expected a string")
	}
	for p.i++; p.i < len(p.b); p.i++ {
		switch p.b[p.i] {
		case '\\':
			p.i++
		case '"':
			p.i++
			var s string
			err := json.Unmarshal(p.b[start:p.i], &s)
			return s, err
		}
	}
	return "", errors.New("unterminated string")
}

// style is how the file is laid out, so inserted text matches it.
type style struct {
	unit  string // one level of indentation
	nl    string
	colon string // between a key and its value
}

// defaultStyle is what Claude Code writes: JSON.stringify(v, null, 2).
var defaultStyle = style{unit: "  ", nl: "\n", colon: ": "}

func detectStyle(b []byte, root *jnode) style {
	st := defaultStyle
	if bytes.Contains(b, []byte("\r\n")) {
		st.nl = "\r\n"
	}
	if len(root.kids) == 0 {
		return st
	}
	if bytes.IndexByte(b[root.start:root.end], '\n') < 0 {
		st.nl, st.unit = "", "" // all on one line: so is everything inserted
	} else {
		lead := b[root.start+1 : root.keyAt[0]]
		if i := bytes.LastIndexByte(lead, '\n'); i >= 0 && i+1 < len(lead) {
			st.unit = string(lead[i+1:])
		}
	}
	if gap := b[root.keyEnd[0]:root.kids[0].start]; !bytes.ContainsAny(gap, " \t") {
		st.colon = ":"
	}
	return st
}

// multiline reports whether a container puts its items on their own
// lines. An empty one is opened up like the rest of the file (in a file
// on one line, nl and unit are empty, so it stays on one line).
func multiline(b []byte, n *jnode) bool {
	if len(n.kids) == 0 {
		return true
	}
	return bytes.IndexByte(b[n.start:n.childStart(0)], '\n') >= 0
}

// edit replaces data[start:end] with text.
type edit struct {
	start, end int
	text       string
}

func (st style) apply(data []byte, e edit) []byte {
	out := make([]byte, 0, len(data)+len(e.text))
	out = append(out, data[:e.start]...)
	out = append(out, e.text...)
	return append(out, data[e.end:]...)
}

// insertMember adds key: v as the last member of object n, whose own
// depth is depth.
func (st style) insertMember(data []byte, n *jnode, depth int, key string, v any) edit {
	return st.insert(data, n, depth, quote(key)+st.colon+render(v, depth+1, st))
}

// insert adds item (already rendered at depth+1) as the last item of
// container n. After an existing item it copies the separator the file
// already uses between items, so removing item later (removeChild)
// deletes exactly what this inserted.
func (st style) insert(data []byte, n *jnode, depth int, item string) edit {
	ml := multiline(data, n)
	if len(n.kids) == 0 {
		if !ml {
			return edit{n.start + 1, n.end - 1, item}
		}
		return edit{n.start + 1, n.end - 1, st.nl + st.ind(depth+1) + item + st.nl + st.ind(depth)}
	}
	last := n.kids[len(n.kids)-1].end
	sep := ","
	switch {
	case len(n.kids) >= 2:
		sep = string(data[n.kids[0].end:n.childStart(1)])
	case ml:
		sep = "," + st.nl + st.ind(depth+1)
	}
	return edit{last, last, sep + item}
}

// removeChild deletes item i of container n with the separator before it
// (or after it, for the first item).
func removeChild(n *jnode, i int) edit {
	switch {
	case len(n.kids) == 1:
		return edit{n.start + 1, n.end - 1, ""}
	case i > 0:
		return edit{n.kids[i-1].end, n.kids[i].end, ""}
	default:
		return edit{n.childStart(0), n.childStart(1), ""}
	}
}

func (st style) ind(depth int) string { return strings.Repeat(st.unit, depth) }

// obj is a JSON object with its keys in order.
type obj []kv

type kv struct {
	k string
	v any
}

// render writes v as JSON.stringify(v, null, indent) would, at depth.
func render(v any, depth int, st style) string {
	switch v := v.(type) {
	case string:
		return quote(v)
	case int:
		return strconv.Itoa(v)
	case []any:
		if len(v) == 0 {
			return "[]"
		}
		parts := make([]string, len(v))
		for i, x := range v {
			parts[i] = st.ind(depth+1) + render(x, depth+1, st)
		}
		return "[" + st.nl + strings.Join(parts, ","+st.nl) + st.nl + st.ind(depth) + "]"
	case obj:
		if len(v) == 0 {
			return "{}"
		}
		parts := make([]string, len(v))
		for i, m := range v {
			parts[i] = st.ind(depth+1) + quote(m.k) + st.colon + render(m.v, depth+1, st)
		}
		return "{" + st.nl + strings.Join(parts, ","+st.nl) + st.nl + st.ind(depth) + "}"
	}
	panic(fmt.Sprintf("render: %T", v))
}

// quote writes s as a JSON string, leaving <, > and & as they are.
func quote(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}
