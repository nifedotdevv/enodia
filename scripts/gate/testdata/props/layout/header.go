// Package layout renders the parts every page shares.
package layout

import "example.com/shop/ui"

// Header is the bar at the top of every page.
func Header() string {
	return `<header>` + ui.Button(ui.Props{Label: "Sign in", Href: "/login"}) + ui.Button(ui.Props{Label: "Cart", Href: "/cart"}) + `</header>`
}
