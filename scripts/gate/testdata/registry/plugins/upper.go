package plugins

import "strings"

// Upper prints its arguments in upper case.
var Upper = Plugin{
	Name:    "upper",
	Summary: "prints its arguments in upper case",
	Run: func(args []string) (string, error) {
		return strings.ToUpper(strings.Join(args, " ")), nil
	},
}
