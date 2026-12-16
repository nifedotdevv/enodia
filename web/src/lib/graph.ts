// Geometry of the hero's git graph, shared by the build (the still frame)
// and the animation script.
//
// The graph is the gate demo's real repository: main, and agent/rename and
// agent/ctx forking from the same commit (e4b899b). Lanes are concentric
// arcs around a centre just outside the bottom-right corner of the view
// box, like `git log --graph` bent into a semicircle. An angle `a` is in
// degrees from due west of the centre, clockwise towards due north: a = 0
// is the bottom, a = 90 the top.
import { snapshots } from '../data/gate';

export const VIEW = { w: 600, h: 720 };
export const C = { x: 640, y: 760 };

export const LANES = { main: 420, rename: 486, ctx: 552 } as const;
export type Agent = 'rename' | 'ctx';
export const BRANCH: Record<Agent, keyof typeof snapshots> = { rename: 'agent/rename', ctx: 'agent/ctx' };

/** Where both branches leave main: the base commit, e4b899b. */
export const BASE_ANGLE = 14;
/** Where each fork reaches its own lane. */
export const FORK_END: Record<Agent, number> = { rename: 26, ctx: 32 };

/**
 * Snapshot dots are spaced by real time: the first snapshots (20:33:59)
 * sit at SNAP_FROM, and each second of the run adds SNAP_PER_SECOND.
 */
const SNAP_FROM = 35;
const SNAP_PER_SECOND = 4.2;
const toSeconds = (hms: string) => {
  const [h, m, s] = hms.split(':').map(Number);
  return h * 3600 + m * 60 + s;
};
const t0 = toSeconds(snapshots['agent/ctx'][0].at);

/** Each agent's trail: its snapshot hashes at their angles, then its commit. */
export const TRAIL_COMMIT_ANGLE = 85;
export function trailOf(agent: Agent, commit: string) {
  const snaps = snapshots[BRANCH[agent]].map((s) => ({
    hash: s.hash as string,
    at: s.at as string,
    angle: SNAP_FROM + (toSeconds(s.at) - t0) * SNAP_PER_SECOND,
    commit: false,
  }));
  return [...snaps, { hash: commit, at: '', angle: TRAIL_COMMIT_ANGLE, commit: true }];
}

/** How far the two agents leave their lanes towards each other. */
export const BEND = 22;

/** The pair travels from `from` to `to` in `seconds`, then starts again. */
export const TRIP = { seconds: 30, from: 32, to: 94 };

/** The conflict story repeats every CYCLE seconds. */
export const CYCLE = 8;
/** Inside each cycle, in seconds: bend in, flag the conflict, ease apart. */
export const BEATS = { bendIn: 1.2, bendInEnd: 2.2, flag: 2.25, unflag: 5.2, apartEnd: 6.4 };

/** Position along the trip at time t (seconds), with a short fade at both ends. */
export function trip(t: number): { angle: number; opacity: number } {
  const p = (t / TRIP.seconds) % 1;
  return { angle: TRIP.from + (TRIP.to - TRIP.from) * p, opacity: Math.min(1, p / 0.03, (1 - p) / 0.03) };
}

/**
 * A trail dot's look, by how far (in degrees) the agent has moved past it:
 * not there yet, then written at full strength and fading to a faint mark
 * that stays, so the lane keeps its history. A dot's hash shows once
 * the agent is clear of it (so the two labels never meet) and fades out
 * a few dots later.
 */
export function dotLook(behind: number): { dot: number; label: number } {
  if (behind < 0) return { dot: 0, label: 0 };
  const label = Math.max(0, Math.min(1, (behind - 3) / 1.5, (18 - behind) / 4));
  return { dot: Math.max(0.3, 1 - behind / 30), label: label < 0.05 ? 0 : label };
}

/**
 * The page opens on this moment: the conflict flagged, with a few
 * snapshots behind each agent. It is the still frame for reduced motion
 * and no JS, and the animation starts from it.
 */
export const START = 12.6;
export const STILL = { angle: trip(START).angle, bend: 1 };

const rad = (deg: number) => (deg * Math.PI) / 180;

export function pt(r: number, a: number): [number, number] {
  return [C.x - r * Math.cos(rad(a)), C.y - r * Math.sin(rad(a))];
}

const f = (n: number) => Math.round(n * 10) / 10;

/** An arc along one lane from angle a1 to a2 (a1 < a2). */
export function arc(r: number, a1: number, a2: number): string {
  const [x1, y1] = pt(r, a1);
  const [x2, y2] = pt(r, a2);
  return `M${f(x1)} ${f(y1)}A${r} ${r} 0 0 1 ${f(x2)} ${f(y2)}`;
}

/** A branch between two lanes: an S-curve from radius r1 at a1 to radius r2 at a2. */
export function fork(r1: number, r2: number, a1: number, a2: number): string {
  const steps = 18;
  let d = '';
  for (let i = 0; i <= steps; i++) {
    const t = i / steps;
    const s = t * t * (3 - 2 * t);
    const [x, y] = pt(r1 + (r2 - r1) * s, a1 + (a2 - a1) * t);
    d += `${i ? 'L' : 'M'}${f(x)} ${f(y)}`;
  }
  return d;
}

/** Ease in and out (cubic). */
export function ease(t: number): number {
  const c = Math.min(1, Math.max(0, t));
  return c < 0.5 ? 4 * c * c * c : 1 - Math.pow(-2 * c + 2, 3) / 2;
}

/** The bend (0..1) and whether the conflict is flagged, at time t in a cycle. */
export function beat(t: number): { bend: number; flagged: boolean } {
  const b = BEATS;
  let bend = 0;
  if (t >= b.bendIn && t < b.bendInEnd) bend = ease((t - b.bendIn) / (b.bendInEnd - b.bendIn));
  else if (t >= b.bendInEnd && t < b.unflag) bend = 1;
  else if (t >= b.unflag && t < b.apartEnd) bend = 1 - ease((t - b.unflag) / (b.apartEnd - b.unflag));
  return { bend, flagged: t >= b.flag && t < b.unflag };
}
