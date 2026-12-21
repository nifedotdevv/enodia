// Package ui holds the shop's shared components.
package ui

import "html"

// Props are a Button's label, link and style.
type Props struct {
	Label   string
	Href    string
	Primary bool
}

// Button renders a link styled as a button.
func Button(p Props) string {
	class := "btn"
	if p.Primary {
		class += " btn-primary"
	}
	return `<a class="` + class + `" href="` + html.EscapeString(p.Href) + `">` + html.EscapeString(p.Label) + `</a>`
}
