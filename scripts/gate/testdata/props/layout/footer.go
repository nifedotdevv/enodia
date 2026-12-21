package layout

import "example.com/shop/ui"

// Footer is the bar at the bottom of every page.
func Footer() string {
	return `<footer>` + ui.Button(ui.Props{Label: "Contact us", Href: "/contact"}) + `</footer>`
}
