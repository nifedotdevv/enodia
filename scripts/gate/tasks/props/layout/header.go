// Package layout renders the parts every page shares.
package layout

import "example.com/shop/ui"

// Header is the bar at the top of every page.
func Header() string {
	return `<header>` + ui.Button("Sign in") + ui.Button("Cart") + `</header>`
}
