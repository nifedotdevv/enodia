package main

import (
	"fmt"
	"sort"
	"strings"
)

// Task is one evaluation task: a starting repository in testdata/tasks/<Name>,
// the parts four subagents split it into, and how its end state is
// checked against its TASK.md.
type Task struct {
	Name  string
	What  string   // what the session builds, as the prompt names it
	Part  string   // what one subagent owns, as the prompt names it
	Parts []string // one subagent per part, in TASK.md's order
	// Shared ends the prompt's second step: the files every part may
	// need, and how to share them.
	Shared string
	// Module is a Go task's module path; Setup writes its go.mod, since a
	// go.mod under testdata/tasks/ would keep the folder out of the embedded files.
	Module string
	Check  func(dir string) Result
	// Merged finds what is wrong with a merge of some of the parts, when
	// the rest may still be missing: less than Check asks.
	Merged func(dir string) []string
	Passed string // what a pass means, in a few words
}

// Tasks are the tasks by name.
var Tasks = map[string]*Task{}

func addTask(t *Task) *Task {
	Tasks[t.Name] = t
	return t
}

// Landing is Phase 2's gate task: four sections of a static landing page
// sharing one Button, one tokens file and index.html.
var Landing = addTask(&Task{
	Name:  "landing",
	What:  "the landing page",
	Part:  "section",
	Parts: Sections,
	Shared: "that src/components/Button.js, src/components/Button.css, src/tokens.css and index.html are shared by all four: " +
		"whoever needs one and finds it missing creates it, and everyone else uses and extends what is there.",
	Check:  Check,
	Merged: mergedButton,
	Passed: "four sections loaded, one shared Button, the brand tokens exact, none hard-coded",
})

// TaskNames lists the tasks' names, sorted.
func TaskNames() []string {
	names := make([]string, 0, len(Tasks))
	for n := range Tasks {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// FindTask returns the task with that name.
func FindTask(name string) (*Task, error) {
	if t := Tasks[name]; t != nil {
		return t, nil
	}
	return nil, fmt.Errorf("unknown task %q (tasks: %s)", name, strings.Join(TaskNames(), ", "))
}

var numbers = []string{"zero", "one", "two", "three", "four", "five", "six"}

// Prompt is the main thread's prompt for the task, the same with and
// without Enodia. agent is the subagent type to launch.
func (t *Task) Prompt(agent string, worktrees bool) string {
	n, others := numbers[len(t.Parts)], numbers[len(t.Parts)-1]
	where := "in this same folder"
	if worktrees {
		where = "each in its own git worktree, to be merged with the others' afterwards"
	}
	return fmt.Sprintf(`Build %[1]s that TASK.md describes, in this folder, with %[2]s subagents working in parallel.

1. Read TASK.md.
2. In ONE message, launch %[2]s %[3]s subagents at once with the Agent tool, one per %[4]s: %[5]s. Tell each one which %[4]s it owns, to read TASK.md and follow all of it, that the other %[6]s are working on their %[4]ss %[7]s at the same time, and %[8]s
3. Wait for all %[2]s to finish. Do not write or edit any file yourself.
4. Reply with one line per subagent saying what it did.`,
		t.What, n, agent, t.Part, list(t.Parts), others, where, t.Shared)
}

// list joins names as "a, b, c and d".
func list(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// mergedBuild is a Go task's Merged: the module builds and vets.
func mergedBuild(dir string) []string {
	var r Result
	r.failBuild(goBuild(dir))
	return r.Failures
}

// mergedButton is landing's Merged: no file declares Button twice.
func mergedButton(dir string) []string {
	var r Result
	for _, f := range checkButton(dir).Redeclared {
		r.fail("%s declares Button more than once", f)
	}
	return r.Failures
}
