package plugins

import "strings"

// Reverse prints its arguments in reverse order.
var Reverse = Plugin{
	Name:    "reverse",
	Summary: "prints its arguments in reverse order",
	Run: func(args []string) (string, error) {
		out := make([]string, len(args))
		for i, a := range args {
			out[len(args)-1-i] = a
		}
		return strings.Join(out, " "), nil
	},
}
