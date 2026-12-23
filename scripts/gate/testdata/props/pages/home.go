package pages

import "example.com/shop/ui"

// Home is the home page.
func Home() string {
	return "<h1>Welcome to Shop</h1>" + ui.Button(ui.Props{Label: "Get started", Href: "/signup", Primary: true})
}
