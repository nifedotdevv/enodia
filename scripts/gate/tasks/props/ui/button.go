// Package ui holds the shop's shared components.
package ui

import "html"

// Button renders a link styled as a button.
func Button(label string) string {
	return `<a class="btn">` + html.EscapeString(label) + `</a>`
}
