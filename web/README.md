# Enodia landing page

The one-page site for Enodia: a static [Astro](https://astro.build) build with no UI framework, self-hosted IBM Plex fonts and about 3 KB of JavaScript. Its content follows [docs/landing-page-spec.md](../docs/landing-page-spec.md); [TODO.md](TODO.md) lists what changes when hooks and in-context warnings ship.

```sh
npm ci              # install (Node 22.22 or newer; see .nvmrc)
npm run dev         # local server with reload
npm run build       # build to dist/, then check the size budget
npm run lighthouse  # Lighthouse CI against dist/ (needs Chrome; see below)
```

## What the build checks

- **Numbers come from the Phase 1 report.** `src/data/metrics.ts` reads the page's numbers from `docs/phase-1-report.md` at build time and fails the build if it cannot find them, so the page never shows a number the project has not measured. The test run section also fails the build if its flag time differs from the report's.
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
| `src/components/` | One component per section, plus the command line and code block. `TestRun.astro` (`#run`) shows the newest `enodia status` read from the recorded run beside a four-row timeline; `HowItWorks.astro` walks through the first check; `Hero.astro` sizes and places its copy in the ring's own units, so text and ring keep their proportions at every screen size (its limits are measured for the current headline: re-measure them if the wording changes) |
| `src/scripts/hero-motion.ts` | The hero's motion: the recorded run's snapshots and commits (from `gate.ts`), with round icons between them, travelling one circular orbit along the ring at a constant speed and fading near content and at the hero's edges. Every 12 s the first check's two snapshots turn amber for 3 s and the icons give one amber pulse. Transforms and opacity only; stops off-screen and in hidden tabs; one still frame with reduced motion |
| `src/scripts/ui.ts` | Copy buttons, tabs, the cursor's focus state, figures that play once in view, and the raw-data panels (lane logs, merge-tree output) |
| `src/data/gate.ts` | Everything shown from the gate demo run of 13 Dec 2026: `enodia status` reads, snapshot hashes, branch logs, the first merge check and its output. Its header says where each piece came from |
| `src/data/` (others) | Links, the install command, the metrics |

## Rules

- Show only what works today. No phases, milestones or features that aren’t built.
- Build every number from a measurement in `docs/`, and every status line, hash and timestamp from a real run (`src/data/gate.ts`).
- No third-party scripts, trackers, fonts or CDNs. Astro's own telemetry is off in every npm script.
- Tools appear as plain text labels, never as vendor logos.
