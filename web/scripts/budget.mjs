// Checks the built page against the performance budget in
// docs/landing-page-spec.md: JavaScript under 30 KB compressed and the
// first load under 500 KB. Text files are measured gzipped (what a static
// host sends); fonts and images as they are. Exits 1 when over budget.
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join, extname, relative } from 'node:path';
import { gzipSync } from 'node:zlib';

const DIST = new URL('../dist/', import.meta.url).pathname;
const BUDGET = { js: 30 * 1024, total: 500 * 1024 };
const TEXT = new Set(['.html', '.js', '.css', '.svg', '.json', '.txt', '.xml']);

function walk(dir) {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    return statSync(path).isDirectory() ? walk(path) : [path];
  });
}

const files = walk(DIST).map((path) => {
  const raw = readFileSync(path);
  const ext = extname(path);
  const sent = TEXT.has(ext) ? gzipSync(raw, { level: 9 }).length : raw.length;
  return { path: relative(DIST, path), ext, raw: raw.length, sent };
});

const kb = (n) => `${(n / 1024).toFixed(1)} KB`;
const sum = (list) => list.reduce((a, f) => a + f.sent, 0);

// Astro inlines small scripts into the HTML; count those as JavaScript too
// (they are already part of the HTML's size in the total).
const inline = files
  .filter((f) => f.ext === '.html')
  .flatMap((f) => [...readFileSync(join(DIST, f.path), 'utf8').matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/g)])
  .map((m, i) => ({ path: `inline script ${i + 1}`, ext: '.js', raw: m[1].length, sent: gzipSync(m[1], { level: 9 }).length }));

const js = [...files.filter((f) => f.ext === '.js'), ...inline];
const total = sum(files);

console.log('\nBuilt page (sizes as sent: text gzipped, fonts as is)');
for (const f of files.sort((a, b) => b.sent - a.sent)) {
  console.log(`  ${kb(f.sent).padStart(9)}  ${f.path}${TEXT.has(f.ext) ? ` (${kb(f.raw)} raw)` : ''}`);
}
console.log(`  JavaScript: ${kb(sum(js))} of ${kb(BUDGET.js)} (${js.length} scripts, ${inline.length} inline)`);
console.log(`  First load: ${kb(total)} of ${kb(BUDGET.total)}\n`);

let ok = true;
if (sum(js) > BUDGET.js) {
  console.error(`Over budget: JavaScript is ${kb(sum(js))}, the budget is ${kb(BUDGET.js)}.`);
  ok = false;
}
if (total > BUDGET.total) {
  console.error(`Over budget: the first load is ${kb(total)}, the budget is ${kb(BUDGET.total)}.`);
  ok = false;
}
process.exit(ok ? 0 : 1);
