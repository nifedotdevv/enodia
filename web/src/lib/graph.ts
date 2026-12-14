// Geometry of the hero's git graph, shared by the build (static paths and
// the no-JS frame) and the animation script.
//
// Lanes are concentric arcs around a centre just outside the bottom-right
// corner of the view box, so they enter from the bottom and curve up and
// out past the right edge, like `git log --graph` bent into a semicircle.
// An angle `a` is measured in degrees from due west of the centre,
// clockwise towards due north: a = 0 is the bottom, a = 90 the top.

export const VIEW = { w: 600, h: 720 };
export const C = { x: 640, y: 760 };

export const LANES = {
  main: 420,
  ctx: 468,
  rename: 516,
  theme: 564,
  docs: 612,
} as const;

export type LaneName = keyof typeof LANES;

/** How far ctx and rename leave their lanes towards each other. */
export const BEND = 14;

/** Where each branch leaves main: [start angle, angle where it reaches its lane]. */
export const FORKS: Partial<Record<LaneName, [number, number]>> = {
  rename: [7, 17],
  ctx: [19, 25],
};

/** Motion: one trip along the arc, in seconds, and the angles it spans. */
export const TRIPS = {
  pair: { seconds: 32, from: 27, to: 93 },
  theme: { seconds: 38, from: -4, to: 93 },
  docs: { seconds: 45, from: -4, to: 93 },
};

/** Where each trip starts, as a fraction of it, so the lanes are not empty. */
export const PHASE = { pair: 0, theme: 0.62, docs: 0.18 };

/** The conflict story repeats every CYCLE seconds of the pair's trip. */
export const CYCLE = 8;
/** Inside each cycle, in seconds: bend in, flag the conflict, ease apart. */
export const BEATS = { bendIn: 1.2, bendInEnd: 2.2, flag: 2.25, unflag: 5.2, apartEnd: 6.4 };

/** Position along a trip at time t (seconds), with a short fade at both ends. */
export function trip(name: keyof typeof TRIPS, t: number): { angle: number; opacity: number } {
  const { seconds, from, to } = TRIPS[name];
  const p = (t / seconds + PHASE[name]) % 1;
  return { angle: from + (to - from) * p, opacity: Math.min(1, p / 0.04, (1 - p) / 0.04) };
}

/**
 * The page opens on this moment: the conflict, flagged. It is the still
 * frame for reduced motion and no JS, and the animation starts from it.
 */
export const START = 3;
export const STILL = {
  pair: trip('pair', START).angle,
  theme: trip('theme', START).angle,
  docs: trip('docs', START).angle,
  bend: 1,
};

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

/** A branch leaving main: an S-curve from main's radius to the lane's. */
export function fork(r: number, a1: number, a2: number): string {
  const steps = 18;
  let d = '';
  for (let i = 0; i <= steps; i++) {
    const t = i / steps;
    const s = t * t * (3 - 2 * t);
    const [x, y] = pt(LANES.main + (r - LANES.main) * s, a1 + (a2 - a1) * t);
    d += `${i ? 'L' : 'M'}${f(x)} ${f(y)}`;
  }
  return d;
}

/** Angles of the commit dots along a lane, from its start to the edge. */
export function commits(start: number, step = 7.5): number[] {
  const out: number[] = [];
  for (let a = start; a <= 90; a += step) out.push(a);
  return out;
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
