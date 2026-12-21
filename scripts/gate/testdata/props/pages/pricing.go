package pages

import "example.com/shop/ui"

// Pricing is the pricing page.
func Pricing() string {
	return "<h1>Pricing</h1>" +
		ui.Button(ui.Props{Label: "Buy now", Href: "/buy", Primary: true}) +
		ui.Button(ui.Props{Label: "Contact sales", Href: "/contact"})
}
