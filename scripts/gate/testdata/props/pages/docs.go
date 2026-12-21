package pages

import "example.com/shop/ui"

// Docs is the documentation page.
func Docs() string {
	return "<h1>Docs</h1>" + ui.Button(ui.Props{Label: "Read the guide", Href: "/guide"})
}
