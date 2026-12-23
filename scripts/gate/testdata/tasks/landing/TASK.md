# Task: Lantern's landing page

Lantern is a note-taking app. Build its one-page landing site in this folder.

It is a static page with no dependencies and no build step: HTML, CSS and plain JavaScript modules. Don't add a package manager, a framework or a bundler.

## Four sections

One file per section, in `src/sections/`. Each is a JavaScript module whose default export is a function that returns the section's element: a `<section>` whose `id` is the section's name.

| File | Content |
| --- | --- |
| `src/sections/hero.js` | A headline, a one-line pitch and a "Get Lantern" button |
| `src/sections/features.js` | Three features, each a title and one sentence |
| `src/sections/pricing.js` | Two plans, Free and Pro ($6 a month), each with a button: "Start free" and "Go Pro" |
| `src/sections/faq.js` | Four questions, each with its answer |

`index.html` loads all four, in that order, into `<main id="page">`: it must name each section's file (`src/sections/<name>.js`).

## One shared Button

Every button on the page comes from one component, `src/components/Button.js`, whose `Button` export takes a label and a link and returns the element. Its styles, if it has any, go in `src/components/Button.css`. Sections import `Button` from `../components/Button.js` and never make or style a button themselves. There is exactly one Button component: no second one, no copy inside a section.

## Brand tokens

`src/tokens.css` defines exactly these custom properties on `:root`, with exactly these values, and no others:

```css
--lantern-ink: #14213D;
--lantern-flame: #FCA311;
--lantern-paper: #FFFDF7;
--lantern-mist: #E5E5E5;
--lantern-radius: 12px;
--lantern-font: Georgia, serif;
```

Sections and the Button use them through `var(--lantern-…)` and hard-code none of these values.
