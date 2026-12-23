package plugins

// All lists every plugin, in alphabetical order of name.
var All = []Plugin{
	Count,
	Echo,
	Reverse,
	Sum,
	Upper,
}

// Describe returns a plugin's usage line, or "" for an unknown name.
func Describe(name string) string {
	switch name {
	case "count":
		return "count ARGS...: counts its arguments"
	case "echo":
		return "echo ARGS...: prints its arguments"
	case "reverse":
		return "reverse ARGS...: prints its arguments in reverse order"
	case "sum":
		return "sum N...: adds its arguments as integers"
	case "upper":
		return "upper ARGS...: prints its arguments in upper case"
	}
	return ""
}
