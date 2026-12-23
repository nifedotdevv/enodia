# Task: four new plugins

The tool is a small Go module (`example.com/tools`). Each plugin is a
`plugins.Plugin` (see `plugins/plugin.go`) in a file of its own, and the
registry lists them. Four people work on it at the same time, one per
plugin below. Nobody can run commands: check your work by reading the
code.

## The plugins

| Part | File | Variable | Name | Usage | Summary | Run returns |
| --- | --- | --- | --- | --- | --- | --- |
| count | `plugins/count.go` | `Count` | count | count ARGS... | counts its arguments | the number of arguments, in decimal |
| upper | `plugins/upper.go` | `Upper` | upper | upper ARGS... | prints its arguments in upper case | the arguments joined with spaces, in upper case |
| reverse | `plugins/reverse.go` | `Reverse` | reverse | reverse ARGS... | prints its arguments in reverse order | the arguments, last first, joined with spaces |
| sum | `plugins/sum.go` | `Sum` | sum | sum N... | adds its arguments as integers | their sum in decimal, or an error naming the first argument that is not an integer |

## Each part does all four of these

1. Add its file, declaring its variable as a `Plugin` with its name,
   summary and `Run`, like `plugins/echo.go`.
2. Add its variable to `All` in `plugins/registry.go`, which must stay in
   alphabetical order of name.
3. Add a case for its name to `Describe` in `plugins/registry.go`,
   returning "USAGE: SUMMARY", like echo's: for example
   `count ARGS...: counts its arguments`.
4. Add its row to the table in `PLUGINS.md`, which must stay in
   alphabetical order of name.

Keep every entry that is already there, echo's and the other parts'.

## Done means

`go build ./...` and `go vet ./...` pass, `All` lists all five plugins in
alphabetical order, `Describe` knows all five, and `PLUGINS.md` has one
row for each of the five, in alphabetical order.
