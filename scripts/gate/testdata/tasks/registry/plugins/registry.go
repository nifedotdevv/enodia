package plugins

// All lists every plugin, in alphabetical order of name.
var All = []Plugin{
	Echo,
}

// Describe returns a plugin's usage line, or "" for an unknown name.
func Describe(name string) string {
	switch name {
	case "echo":
		return "echo ARGS...: prints its arguments"
	}
	return ""
}
