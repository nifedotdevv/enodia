# Enodia landing page

The one-page site for Enodia: a static [Astro](https://astro.build) build with no UI framework, self-hosted IBM Plex fonts and about 2 KB of JavaScript. Its content follows [docs/landing-page-spec.md](../docs/landing-page-spec.md); [TODO.md](TODO.md) lists what changes when Phase 2 ships.

```sh
npm ci              # install (Node 22.22 or newer; see .nvmrc)
npm run dev         # local server with reload
npm run build       # build to dist/, then check the size budget
npm run lighthouse  # Lighthouse CI against dist/ (needs Chrome; see below)
```

## What the build checks

- **Numbers come from the Phase 1 report.** `src/data/metrics.ts` reads the page's numbers from `docs/phase-1-report.md` at build time and fails the build if it cannot find them, so the page never shows a number the project has not measured. The test run's timeline also fails the build if its flag time differs from the report's.
- **Size budget.** `scripts/budget.mjs` runs after every build and fails it if JavaScript is over 30 KB compressed (inline scripts included) or the first load is over 500 KB.
- **Lighthouse.** `lighthouserc.json` fails below 95 for performance or accessibility (median of three runs), over the size budget, or with layout shift. CI runs it on every change to `web/`.

To run Lighthouse locally, point it at a Chrome or Chromium binary. On Linux distributions that block Chrome's sandbox (Ubuntu 23.10 and later), add `--no-sandbox`, as CI does:

```sh
CHROME_PATH=/path/to/chrome npx lhci autorun --collect.settings.chromeFlags="--headless=new --no-sandbox"
```

Scores from a busy machine are unreliable: Lighthouse slows the CPU 4 times on top of whatever else is running. The report's `benchmarkIndex` should be above 1000.

## Where things are

| Path | What |
| --- | --- |
| `src/pages/index.astro` | Page shell: head, font loading, section order |
| `src/components/` | One component per section, plus the git graph, command line and code block |
| `src/lib/graph.ts` | The hero graph's geometry and timing, shared by the build and the animation |
| `src/scripts/hero.ts` | The hero animation (transforms and opacity only; pauses off-screen; none with reduced motion) |
| `src/scripts/ui.ts` | Copy buttons, tabs, the cursor's focus state, figures that play once in view, and the raw-data panels (lane logs, merge-tree output) |
| `src/data/gate.ts` | Everything shown from the gate demo run of 13 Dec 2026: `enodia status` reads, snapshot hashes, branch logs, the first merge check and its output. Its header says where each piece came from |
| `src/data/` (others) | Links, the install command, the metrics |

## Rules

- Show only commands that work today. Mark anything else with its phase.
- Build every number from a measurement in `docs/`, and every status line, hash and timestamp from a real run (`src/data/gate.ts`).
- No third-party scripts, trackers, fonts or CDNs. Astro's own telemetry is off in every npm script.
- Tools appear as plain text labels, never as vendor logos.
