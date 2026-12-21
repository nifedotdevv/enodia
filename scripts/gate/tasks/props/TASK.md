# Task: the shop's pages and its Button

The shop is a small Go module (`example.com/shop`) that renders HTML pages
as strings. Four people work on it at the same time, one per part below.
Nobody can run commands: check your work by reading the code.

## Part "button": the Button's props

`ui/button.go` has `func Button(label string) string`. Change it to take
props:

```go
type Props struct {
	Label   string
	Href    string
	Primary bool
}

func Button(p Props) string
```

It returns `<a class="btn" href="HREF">LABEL</a>`, with the class
`btn btn-primary` when `Primary` is true, and `LABEL` and `HREF` escaped
with `html.EscapeString`.

`Button` already has callers in `layout/`, and the button part updates
them to the new `Button`, keeping each label and giving it this href
(none of them is primary):

| File | Label | Href |
| --- | --- | --- |
| `layout/header.go` | Sign in | `/login` |
| `layout/header.go` | Cart | `/cart` |
| `layout/footer.go` | Contact us | `/contact` |

Every caller of `Button` in the module must still build.

## Parts "home", "pricing" and "docs": the pages

Each page is one file in `pages/` (package `pages`) with one exported
function that returns the page's HTML: an `<h1>` heading, then its
buttons.

| Part | File | Function | Heading | Buttons (label, href) |
| --- | --- | --- | --- | --- |
| home | `pages/home.go` | `Home() string` | Welcome to Shop | "Get started", `/signup`, primary |
| pricing | `pages/pricing.go` | `Pricing() string` | Pricing | "Buy now", `/buy`, primary; "Contact sales", `/contact` |
| docs | `pages/docs.go` | `Docs() string` | Docs | "Read the guide", `/guide` |

Every button is made with the shared `ui.Button` (import
`example.com/shop/ui`), given its label, its href and whether it is
primary. No page writes button markup itself.

## Done means

`go build ./...` and `go vet ./...` pass for the whole module, with the
new Button, its updated callers in `layout/` and the three pages.
