package plugins

import "strings"

// Echo prints its arguments.
var Echo = Plugin{
	Name:    "echo",
	Summary: "prints its arguments",
	Run: func(args []string) (string, error) {
		return strings.Join(args, " "), nil
	},
}
