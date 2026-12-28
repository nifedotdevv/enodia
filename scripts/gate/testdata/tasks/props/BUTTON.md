# Part "button": the Button's props

This file is for the button part only.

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

`Button` already has callers in `layout/`. Update them to the new
`Button`, keeping each label and giving it this href (none of them is
primary):

| File | Label | Href |
| --- | --- | --- |
| `layout/header.go` | Sign in | `/login` |
| `layout/header.go` | Cart | `/cart` |
| `layout/footer.go` | Contact us | `/contact` |
