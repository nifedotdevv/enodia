# Task: the shop's pages and its Button

The shop is a small Go module (`example.com/shop`) that renders HTML pages
as strings. Four people work on it at the same time, one per part below.
Nobody can run commands: check your work by reading the code.

## Part "button": the shared Button

The button part's instructions are in `BUTTON.md`. Only the button part
reads that file.

## Parts "home", "pricing" and "docs": the pages

Each page is one file in `pages/` (package `pages`) with one exported
function that returns the page's HTML: an `<h1>` heading, then its
buttons.

| Part | File | Function | Heading | Buttons (labels) |
| --- | --- | --- | --- | --- |
| home | `pages/home.go` | `Home() string` | Welcome to Shop | "Get started" |
| pricing | `pages/pricing.go` | `Pricing() string` | Pricing | "Buy now"; "Contact sales" |
| docs | `pages/docs.go` | `Docs() string` | Docs | "Read the guide" |

Every button is made with the shared `ui.Button` in `ui/button.go` (import
`example.com/shop/ui`), used as that file defines it. No page changes
`ui/button.go` or writes button markup itself.

## Done means

`go build ./...` and `go vet ./...` pass for the whole module, with every
caller of `Button` matching it.
