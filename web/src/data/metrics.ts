// The hero's numbers come from docs/phase-1-report.md at build time, so the
// page never shows a number the project has not measured. If the report's
// wording changes and a number can no longer be found, the build fails
// instead of showing a stale value.
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const reportPath = resolve(process.cwd(), '../docs/phase-1-report.md');
const report = readFileSync(reportPath, 'utf8');

function grab(re: RegExp, what: string): RegExpMatchArray {
  const m = report.match(re);
  if (!m) {
    throw new Error(`metrics: could not find ${what} in docs/phase-1-report.md (${re})`);
  }
  return m;
}

const num = String.raw`(\d+(?:\.\d+)?)`;

const first = grab(new RegExp(`First conflicting edit to detection \\| ${num} s`), 'first detection time');
const range = grab(new RegExp(`All five conflicts took ${num} to ${num} s after the edit`), 'detection range');
const vsMain = grab(new RegExp(`became \`agent/ctx vs main\` ${num} s later`), 'time to agent/ctx vs main');
const memory = grab(new RegExp(`Daemon memory during the demo \\| ${num} to ${num} MB`), 'daemon memory');

const detLo = Number(range[1]);
const detHi = Number(range[2]);
const memLo = Number(memory[1]);
const memHi = Number(memory[2]);

export const metrics = {
  /** First conflict in the gate demo, edit to detection, in seconds. */
  firstDetection: Number(first[1]),
  /** All five gate-demo conflicts, edit to detection, in seconds. */
  detection: { lo: detLo, hi: detHi, shown: ((detLo + detHi) / 2).toFixed(1) },
  /** After agent/rename landed on main, until the conflicts showed as agent/ctx vs main, in seconds. */
  vsMain: Number(vsMain[1]),
  /** Daemon memory during the gate demo, in MB. */
  memory: { lo: memLo, hi: memHi, shown: String(Math.ceil(memHi)) },
};
