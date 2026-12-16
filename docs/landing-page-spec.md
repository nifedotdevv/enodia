# Enodia landing page: design spec

Dec 14, 2026 · @Olanihun Daniel Oluwanifemi

A minimal one-page site that explains what Enodia does and gets a developer from "what is this?" to a running install in under five minutes. Warm light sections, one dark navy band, and a hero drawn as a git graph: every element is Enodia's own. The source is in [`web/`](../web/); [`web/TODO.md`](../web/TODO.md) lists what changes when Phase 2 ships.

## Goal and audience

The page has two jobs: make a developer understand Enodia in about 10 seconds, and get them to a working install in under 5 minutes.

- **Audience:** developers who already run Claude Code, Codex, Cursor or similar tools, and have started running several agents at once.
- **What they should leave knowing:** parallel agents break each other's work; Enodia watches each agent's worktree and flags conflicts while the agents are still writing, before anyone merges; it runs locally beside the tools they already use. Warnings inside each agent's own context come in Phase 2.
- **Primary action:** copy the install command.
- **Secondary action:** star or open the GitHub repo.
- **Not in scope:** pricing, sign-up, blog, team pages, testimonials. One page, no accounts.

**Honesty rule.** The page claims only what works today. Anything planned carries its phase as a tag (`Phase 2`, `Phase 3`, `later`), every number comes from a measurement in `docs/`, and every terminal output shown is real.

## Page structure

Seven sections on one scrolling page, alternating warm light and dark navy so the eye gets a rest halfway down.

| # | Section | Background | Job | Key content |
| --- | --- | --- | --- | --- |
| 1 | Nav | Light, floating pill | Orientation | Logo · How it works · Install · FAQ · GitHub button |
| 2 | Hero | Light | Explain in 10 s | Headline, subtext, install command, a git graph of agents' branches, 3 measured metrics, real `enodia status` output |
| 3 | The problem | Light | Make the pain concrete | Three items, each with the real git output: merge-time surprises, duplicate work, overwritten files |
| 4 | How it works | Dark navy | Show the mechanism | Agents' branches run into one test merge; the result is a status line now and an in-context warning in Phase 2; 3 steps: watch, check, warn (Phase 2) |
| 5 | Install | Light | Get them running | OS tabs, 4 numbered steps with copyable code |
| 6 | Works with + FAQ | Light | Remove doubts | Text labels of tools with phase tags, then an accordion FAQ |
| 7 | Footer | Dark navy | Close | One-line CTA, install command, GitHub, docs and licence links |

## Hero

The hero tells the product story in one loop: agents' branches run side by side like `git log --graph`; when two of them bend toward each other, Enodia flags the conflict and they ease apart.

**Left column**

- Pill label: `FROM BRANCH TO MERGE`
- Headline: "Parallel AI agents." (weight 600) / "Without the merge hell." (weight 400, muted)
- Subtext: "Enodia watches every coding agent you run, each in its own git worktree, and flags the moment their work starts to conflict, while they are still writing it. It runs locally, beside the tools you already use."
- Actions: primary button "Install Enodia" (scrolls to the install section) and "View on GitHub".
- Command line: the install command with a `$` prompt (not copied) and a copy button. Under it: "Needs Go 1.24+ and git 2.38+. Homebrew is coming soon."
- Metrics, under the copy: real, measured numbers only, read from `docs/phase-1-report.md` at build time, with a link to the report:
  - "0.6 s / edit to conflict flagged" (0.57 to 0.66 s in the two-agent test)
  - "14 MB / daemon memory" (13.5 to 13.8 MB)
  - "0 / files Enodia edits" (read-only by design)
- Status block: real `enodia status` output from the Phase 1 gate demo, in mono. It switches between two reads taken 51 ms apart: the overlap on `money.go` with "Conflicts: not checked yet", then "Conflicts (1)  content  money.go  agent/ctx x agent/rename". Repository path shortened.

**Right side: the git graph**

- **Lanes:** five concentric arcs, like branch lanes in `git log --graph`: `main` and four agents (`ctx`, `rename`, `theme`, `docs`), forking off `main`, with commit dots along each lane.
- **Agents:** small labelled navy nodes that travel along their lanes, each with a short trail.
- **The conflict:** every 8 s, `ctx` and `rename` bend toward each other. A short amber tick joins them, both get an amber ring, and a flag line appears, styled as Enodia's own status output rather than a message to an agent: `conflict  ctx x rename  money.go  0.59s`. Then the lanes ease apart.
- No Enodia logo sits on the graph: Enodia is shown through its effect (the flag and the lanes easing apart), not as another moving object.

## How it works

The dark navy band shows the mechanism in one picture: the agents' branches and `main` run down into one test merge, and the result comes out below it.

**Layout (two columns, desktop)**

- **Left column:** pill label `HOW IT WORKS`, heading "See your agents work as one team.", one paragraph, then three expandable steps (only one open at a time, first open by default).
- **Right column:** a panel in a lighter navy. Top row: chips `agent/ctx`, `agent/rename`, `agent/theme`, `agent/docs`, `main` (short names on phones). Lines run from each chip into a merge node labelled `git merge-tree --write-tree`. Below it: the status result (`Conflicts (1)` and the conflict line), then a dashed slot for the Phase 2 warning card.

**Copy**

- Paragraph: "Enodia runs quietly beside your agents. It sees every change they make, test-merges their work in the background, and reports a conflict the moment it exists, before anyone merges. In Phase 2, the next milestone, it will also tell the right agent, in its own context, before it edits something a teammate already changed."
- Step 1, **Watch:** "Every agent's edits are seen within a second, uncommitted work included, from each agent's own git worktree. No setup inside the agents."
- Step 2, **Check:** "Enodia test-merges overlapping work with `git merge-tree`, inside git's object store and without touching your files, so it reports real conflicts, not guesses."
- Step 3, **Warn** (tagged `Phase 2`): "The agent about to collide gets a short warning in its own context, just before the edit, and adapts. Today the same facts show in `enodia status`."

**Warning card contents (Phase 2 example)**

Titled "Warning for agent/ctx, in its own context", with a `Phase 2` tag. It tells the same story as the hero.

| Row | Text |
| --- | --- |
| File | `money.go` |
| Changed by | agent/rename, 0.59 s ago |
| Conflict | content, with your uncommitted edit |

**Behaviour:** opening a step highlights the matching part of the picture: Watch lights the lines, Check pulses the merge node, Warn slides the card into its slot.

## Install guide

Four numbered steps on a light background, each with a code block and a copy button, so a developer can follow along in a terminal without reading anything else.

**Layout:** pill label `INSTALL`, heading "Running in under five minutes.", then four rows: number, title, one sentence, code block. OS tabs (**macOS**, **Linux**, **From source**) sit inside step 1 and change only that step.

| Step | Title | Sentence | Code |
| --- | --- | --- | --- |
| 1 | Install | One binary with no runtime. Until Homebrew is ready, Go builds it for you. | macOS and Linux: `go install github.com/nifedotdevv/enodia/cmd/enodia@latest` · From source: `git clone https://github.com/nifedotdevv/enodia.git` then `cd enodia && make build` |
| 2 | Check your machine | Confirms git 2.38 or newer and that you are inside a git repository. | `cd your-repo` then `enodia doctor` |
| 3 | Give each agent a worktree, then start Enodia | Start each agent in its own worktree. Enodia runs in the background and watches them all. | `git worktree add -b agent/a ../your-repo-a`, `git worktree add -b agent/b ../your-repo-b`, then `enodia up` |
| 4 | See what your agents are doing | Lists each agent's changes, the files they share and any real conflicts. In scripts, `--check` exits 1 on a conflict. | `enodia status` |

**After the steps:** a small success box: "That's it. Keep working as usual. Run `enodia status` any time to see what your agents are doing, and `enodia down` to stop." Beside it, tagged `Phase 2`: "`enodia install claude-code` will add hooks, so the warning lands in the agent's own context before the edit."

**Code block spec:** monospace, dark navy background, light text, a `$` prompt in muted colour that is not copied, a copy button beside the code that switches to "Copied" for 2 s.

**Honesty rule:** never show a command that doesn't work yet. Until Homebrew is published, the macOS and Linux tabs show the Go command with a note "Homebrew coming soon". `enodia init` and `enodia install` print "not implemented yet" in Phase 1, so neither is a step.

## Works with, FAQ and footer

**Works with.** Heading "The agents you already run." Enodia watches files, not tools, so any agent that edits its own git worktree is covered today. Tools are plain text labels in mono, never vendor logos, each with a tag saying when warnings inside that tool's own context arrive:

| Label | Tag |
| --- | --- |
| git 2.38+ | required |
| Claude Code | Phase 2 |
| MCP clients | Phase 2 |
| Codex, Cursor, Gemini CLI | later |

**FAQ.** Left: category tabs (General, Technical, Safety and privacy), and below them "Didn't find your answer?" with an "Open an issue" button linking to GitHub. Right: an accordion per category, one item open at a time, the open item on a tinted card.

| Category | Question | Answer |
| --- | --- | --- |
| General | What is Enodia? | A small local tool that runs beside your AI coding agents and spots overlapping and conflicting work while they are still writing it, before anyone merges. |
| General | Do I have to change how I prompt? | No. Give each agent its own git worktree and prompt it exactly as you do now. Enodia works in the background. |
| General | How many agents can it handle? | It is built and tested for 2 to 5 agents at once on one repository. |
| Technical | Does it work with subagents? | Yes, when each subagent works in its own git worktree. Subagents that share one folder are planned for Phase 3. |
| Technical | Will it slow my machine or my agents down? | No. It sits idle when nothing changes (0% CPU over a minute idle in our measurements), runs its work at low priority and uses about 14 MB of memory with five agents. Agents never wait on it. |
| Technical | How does it find conflicts? | It snapshots each agent's work, uncommitted changes included, and test-merges agents that touch the same files with `git merge-tree --write-tree`, inside git's object store. No working folder, no checkout. |
| Safety and privacy | Does it change my code? | Never. It only reads your work. To test-merge, it writes snapshots into git's object store with no branch or ref pointing at them, and git's normal cleanup removes them. It never edits files, switches branches, commits to your branches or pushes. |
| Safety and privacy | Does anything leave my machine? | No. It runs locally, talks over a socket only your user account can open, has no network listener and no telemetry. |

**Footer (dark navy).** One large line: "Let your agents work like a team." Below it: the install command in a copyable line and a GitHub button, then a thin row with Docs · GitHub · Licence (Apache 2.0) · © 2026 Enodia.

## Visual system

Calm and technical: warm off-white pages, deep navy ink, and one amber accent used only for actions and warnings. The amber nods to Enodia's mythology (the torch-bearing guardian of crossroads).

**Colour**

| Token | Hex | Use |
| --- | --- | --- |
| `paper` | #F5F4F1 | Page background |
| `surface` | #FFFFFF | Cards, command line, accordion items |
| `tint` | #E9E6E0 | Open FAQ item, pill labels, light code blocks |
| `ink` | #1A2238 | Headings, body text, logo mark, focus ring on light sections |
| `ink-muted` | #5F6474 | Secondary text, captions |
| `navy` | #141A2B | How it works band, footer, code blocks |
| `navy-raised` | #1F2840 | Panels on navy |
| `on-navy` / `on-navy-muted` | #E9E6E0 / #A9B0C2 | Text on navy |
| `amber` | #F2A22C | Primary button (with navy text), conflict tick and rings, warning borders, focus ring on navy |
| `amber-ink` | #8F5A00 | Amber text on light backgrounds ("conflict" in the flag line) |

The first draft's orange (#E8692C) gave white text only 3.2:1, so the accent became a lighter amber carrying navy text. There is no green: the page has no "resolved" state to show. Every text and background pair meets WCAG AA.

**Type**

- **IBM Plex Sans** for headings and body, **IBM Plex Mono** for code, labels, buttons and terminal output. Self-hosted, Latin only, weights 400 and 600.
- Hero headline up to 58 px, weight 600, tight tracking; second line weight 400.
- Section heading up to 40 px, weight 600.
- Body 17/28 px. Small labels 12 px uppercase mono inside pills.

**Spacing and shape**

- 8 px grid. Content max width 1120 px. Section padding from 72 px on phones to 128 px on desktop.
- Corners: 4, 8 and 16 px by size, buttons and pills fully rounded.
- Shadow (light sections only): 0 8 24 px at 6% navy. No gradients.

**Components**

| Component | Spec |
| --- | --- |
| Pill label | `tint` fill, 12 px uppercase mono `ink-muted` text, e.g. `FROM BRANCH TO MERGE` |
| Primary button | `amber` fill, navy uppercase mono text, pill shape, 44 px tall |
| Secondary button | White fill, `ink` text, pill shape; on navy, outline only |
| Command line | Plex Mono, `surface` fill, `$` prompt muted and not copied, a blinking block cursor, copy button on the right |
| Status block | Real `enodia status` output in mono; the conflict lines get an amber left border |
| Accordion item | 1 px divider; open item gets a `tint` fill |
| Code block | `navy` fill, light text, copy button beside the code |
| Tag | Mono, 1 px outline: `Phase 2`, `later`; `required` in ink |

**The one memorable detail:** the command line behaves like a terminal. Its block cursor blinks at a terminal's rate, then stays solid; it turns hollow when the window loses focus, as a real terminal's does; and copying prints `# copied` on the line below.

## Motion, responsive layout and accessibility

Motion explains the product (branches converging, Enodia flagging them) and never blocks reading.

**Motion**

- **Hero graph:** agents travel along their lanes, one trip every 32 to 45 s. Every 8 s `ctx` and `rename` bend toward each other; the amber tick, rings and flag line appear, the status block switches to its second read, and the lanes ease apart. The animation starts after the page has loaded, runs at most 30 frames a second, pauses off-screen and holds while the status block is pointed at or focused. A Pause button stops it.
- **How it works:** lines draw in from top to bottom when the band scrolls into view; opening a step highlights its part of the picture.
- **Everything else:** state changes only (hover, focus, open, copied). No scroll fades, no parallax, no scroll-jacking.
- **Reduced motion:** with `prefers-reduced-motion`, the graph shows its conflict frame, still; lines appear drawn; the cursor doesn't blink; there is no Pause button.
- Animate only `transform` and `opacity`.

**Responsive**

| Width | Hero | How it works | Install |
| --- | --- | --- | --- |
| 1024 px and up | Copy, metrics and status left; graph right, bleeding to the window edge | Two columns | Rows: title left, code right |
| 640 to 1023 px | Copy first, then the graph, metrics and status | Picture above the steps | Rows |
| Under 640 px | Same order; the command wraps at slashes; status and code blocks scroll sideways | Picture above the steps, short chip names | Stacked; code blocks scroll sideways |

**Accessibility**

- All text meets WCAG AA contrast. Focus rings are visible on every control: 2 px ink on light sections, amber on navy.
- The graph is decorative and hidden from screen readers; the status output is real text, and screen readers get its second read.
- Tabs, accordions and copy buttons work from the keyboard with correct ARIA roles; "Copied" (or a failure) is announced politely.
- Code blocks are real text, never images. Without JavaScript, every tab panel shows.

## Build notes and performance budget

A static page that loads instantly matches what Enodia promises: fast and out of the way.

- **Stack:** Astro, static output, no UI framework. Source in this repository under `web/`. Deployment target to be decided (see open questions).
- **Hero graph:** inline SVG; the lanes are static and only the agents' layer moves, with CSS transforms set from a small script.
- **Fonts:** self-hosted IBM Plex Sans and IBM Plex Mono, Latin only, `font-display: swap`.
- **Metrics:** the hero numbers are read from `docs/phase-1-report.md` at build time, and the build fails if they are missing, so the page never shows a number the project hasn't measured.
- **No third parties:** no external scripts, fonts, trackers or CDNs; Astro telemetry is off.
- **CI:** a `web` job runs when `web/`, the Phase 1 report or the workflow changes: it builds, checks the size budget and runs Lighthouse CI against the budget below.

| Budget | Target |
| --- | --- |
| JavaScript | Under 30 KB compressed (tabs, accordion, copy buttons, hero animation) |
| Total page weight | Under 500 KB on first load |
| Largest Contentful Paint | Under 1.5 s on a mid-range phone |
| Lighthouse | 95+ for performance and accessibility |

## Open questions

- [ ] Domain: is `enodia.dev` (or similar) available, and do we launch on it or on GitHub Pages first?
- [ ] Logo mark: the page uses a simple three-way fork (a crossroads). Does it need a designer pass?
- [x] Which agent tools are supported at launch: any agent in its own git worktree; Claude Code and MCP clients get in-context warnings in Phase 2, the others later.
- [x] Licence: Apache 2.0.
- [ ] Hero metrics: keep the three measured numbers, or add the hook latency once Phase 2 is measured?
- [ ] Include a short screen recording of the gate demo once Phase 2 works?
