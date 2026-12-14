# Landing page: what to change when Phase 2 ships

The page only claims what works today. Phase 2 (claims, MCP server, Claude Code hooks, in-context warnings) is shown with a `Phase 2` tag. When Phase 2's gate passes ("the warning lands before the edit"), change these, and update `docs/landing-page-spec.md` to match.

## Install (`src/components/Install.astro`)

- [ ] Add a step with `enodia install claude-code` (and `enodia init`, if it is part of setup by then) between "Give each agent a worktree" and `enodia status`. Check each command against the real binary first: none may print "not implemented yet".
- [ ] Remove the `Phase 2` note under the steps (`.next`).

## How it works (`src/components/HowItWorks.astro`)

- [ ] Warn step: remove `phase: 'Phase 2'` and the sentence "Today the same facts show in `enodia status`."
- [ ] Lede: replace "In Phase 2 it will also tell the right agent…" with present tense.
- [ ] Warning card: remove its `Phase 2` tag and the dashed slot text ("Phase 2: the warning lands…"). Rebuild the card's rows from a real warning the hook printed (file, who changed it, when, conflict type), not from this mock-up.

## Hero (`src/components/Hero.astro`)

- [ ] Subtext: say that Enodia also warns the agent before the edit.
- [ ] The amber flag line is styled as `enodia status` output on purpose. Once hook output is final, it may switch to the warning text an agent really receives, copied from a real run.
- [ ] Metrics (`src/data/metrics.ts`): add the measured hook latency (p99) from the Phase 2 report, read at build time like the others. The build must fail if the number cannot be found.

## Works with and FAQ (`src/components/Faq.astro`)

- [ ] Claude Code and MCP clients: change their tag from `Phase 2` to the `today` style (`tag-now`).
- [ ] "What is Enodia?": it also warns agents before they edit.
- [ ] "Will it slow my machine or my agents down?": add that hooks give up after 200 ms and the agent carries on, once that is measured.
- [ ] "Does it change my code?": once claims are stored under `refs/enodia/`, say so; today the answer says Enodia writes only unreferenced snapshot objects.

## Not Phase 2, but on the same list

- [ ] **Homebrew.** When `brew install enodia` works, the macOS and Linux tabs in `Install.astro` show it, and the "Homebrew coming soon" notes go.
- [ ] **Subagents sharing one folder (Phase 3).** Update the Problem section's note (`Problem.astro`) and the subagents answer in `Faq.astro`.
- [ ] **Codex, Cursor, Gemini CLI (Phase 4).** Change their `later` tags as each gets hooks.
- [ ] **Astro.** `package.json` pins Astro 7.4.1 because later 7.x releases need Node 22.23.4 or newer, and the machine this was built on has 22.23.2. Two moderate advisories affect 7.4.1; neither applies to this static page (dynamic tag names with untrusted attributes, and the `@astrojs/node` image endpoint). Once Node is updated, run `npm install astro@latest` in `web/` and rebuild.
