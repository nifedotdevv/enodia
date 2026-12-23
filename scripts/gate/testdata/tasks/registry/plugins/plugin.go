// Package plugins holds the tool's plugins and the registry that lists
// them.
package plugins

// Plugin is one command the tool runs.
type Plugin struct {
	Name    string
	Summary string
	Run     func(args []string) (string, error)
}
