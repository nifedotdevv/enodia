package plugins

import "strconv"

// Count counts its arguments.
var Count = Plugin{
	Name:    "count",
	Summary: "counts its arguments",
	Run: func(args []string) (string, error) {
		return strconv.Itoa(len(args)), nil
	},
}
