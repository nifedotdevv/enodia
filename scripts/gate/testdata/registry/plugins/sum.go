package plugins

import (
	"fmt"
	"strconv"
)

// Sum adds its arguments as integers.
var Sum = Plugin{
	Name:    "sum",
	Summary: "adds its arguments as integers",
	Run: func(args []string) (string, error) {
		total := 0
		for _, a := range args {
			n, err := strconv.Atoi(a)
			if err != nil {
				return "", fmt.Errorf("%q is not an integer", a)
			}
			total += n
		}
		return strconv.Itoa(total), nil
	},
}
