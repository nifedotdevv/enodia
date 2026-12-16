# Landing page: what to change as features ship

The page only claims what works today: the local daemon, `enodia status` (with `--json` and `--check`), and test merges with `git merge-tree`. Hooks, MCP and in-context warnings are not built and appear nowhere on the page. When they ship, update `docs/landing-page-spec.md` to match and change these.

## Hooks and in-context warnings

- [ ] **Install** (`src/components/Install.astro`): add a step for the hook setup command (for example `enodia install claude-code`) between "Give each agent a worktree" and `enodia status`. Check each command against the real binary first: none may print "not implemented yet".
- [ ] **How it works** (`src/components/HowItWorks.astro`): add a step that shows the warning reaching the agent before its next edit. Build it from a real warning a hook printed (file, who changed it, when, conflict type), not from a mock-up.
- [ ] **FAQ** (`src/components/Faq.astro`): "What is Enodia?" also warns agents before they edit. "Will it slow my machine or my agents down?": add that hooks give up after 200 ms and the agent carries on, once that is measured. "Does it change my code?": once claims are stored under `refs/enodia/`, say so; today the answer says Enodia writes only unreferenced snapshot objects.
- [ ] **Hero** (`src/components/Hero.astro`): subtext says that Enodia also warns the agent before the edit. Add the measured hook latency (p99) to `src/data/metrics.ts`, read from the report at build time. The build must fail if the number cannot be found.

## Other

- [ ] **Homebrew.** When `brew install enodia` works, show it in the macOS and Linux tabs in `Install.astro`.
- [ ] **Subagents sharing one folder.** If Enodia ever covers it, update the subagents answer in `Faq.astro` and add the case to `Problem.astro`.
- [ ] **Per-tool support.** If any agent gets its own integration, say which in the "Works with" list in `Faq.astro`.
- [ ] **Astro.** `package.json` pins Astro 7.4.1 because later 7.x releases need Node 22.23.4 or newer, and the machine this was built on has 22.23.2. Two moderate advisories affect 7.4.1; neither applies to this static page (dynamic tag names with untrusted attributes, and the `@astrojs/node` image endpoint). Once Node is updated, run `npm install astro@latest` in `web/` and rebuild.
