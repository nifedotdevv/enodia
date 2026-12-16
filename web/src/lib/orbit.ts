// Orbital system for the hero: three nested Kepler orbits around one body.
// Pure math, no DOM. Screen coordinates (y grows downward).

export const VIEW = { w: 760, h: 720 };
export const F = { x: 360, y: 360 };
export const E_CC = 0.32;
const PERI_DEG = 156;
const RAD = Math.PI / 180;
// p: focus -> periapsis. q: p turned so motion is counter-clockwise on screen.
const px = Math.cos(PERI_DEG * RAD);
const py = Math.sin(PERI_DEG * RAD);
const qx = py;
const qy = -px;

const A = [130, 210, 290];
const T_OUTER = 96;

export const ORBITS = A.map((a) => {
  const b = a * Math.sqrt(1 - E_CC * E_CC);
  return {
    a,
    b,
    T: T_OUTER * Math.pow(a / 290, 1.5),
    // ellipse centre sits on the far side of the focus from periapsis
    cx: F.x - a * E_CC * px,
    cy: F.y - a * E_CC * py,
    rot: PERI_DEG,
  };
});

// Radius of a character's disc, in viewBox units.
export const DISC = 20;

// The SVG's viewBox: the smallest square, centred on the outer ellipse,
// that holds that orbit plus a disc and an 8-unit margin. Built from the
// geometry, so a disc at the far left or right is never cut off.
const OUT = ORBITS[ORBITS.length - 1];
const HALF =
  Math.max(Math.hypot(OUT.a * px, OUT.b * py), Math.hypot(OUT.a * py, OUT.b * px)) + DISC + 8;
const r1 = (n: number) => Math.round(n * 10) / 10;
export const BOX = [OUT.cx - HALF, OUT.cy - HALF, 2 * HALF, 2 * HALF].map(r1).join(' ');

// orbit index + phase in [0,1)
export const CHARS: { orbit: number; phase: number }[] = [
  { orbit: 0, phase: 0 },
  { orbit: 0, phase: 0.5 },
  { orbit: 1, phase: 0.15 },
  { orbit: 1, phase: 0.65 },
  { orbit: 2, phase: 0.05 },
  { orbit: 2, phase: 0.38 },
  { orbit: 2, phase: 0.71 },
];

export function state(orbit: number, phase: number, t: number) {
  const { a, b, T } = ORBITS[orbit];
  const e = E_CC;
  const M = 2 * Math.PI * (t / T + phase);
  let E = M + e * Math.sin(M);
  for (let i = 0; i < 5; i++) E -= (E - e * Math.sin(E) - M) / (1 - e * Math.cos(E));
  const cE = Math.cos(E);
  const sE = Math.sin(E);
  const x0 = a * (cE - e);
  const y0 = b * sE;
  const k = (2 * Math.PI) / T / (1 - e * cE);
  const u = -a * sE * k;
  const w = b * cE * k;
  const vx = u * px + w * qx;
  const vy = u * py + w * qy;
  return {
    x: F.x + x0 * px + y0 * qx,
    y: F.y + x0 * py + y0 * qy,
    vx,
    vy,
    speed: Math.hypot(vx, vy),
  };
}

const r2 = (n: number) => Math.round(n * 100) / 100;

// A body's wake: where it was over the last `span` seconds, as a path along
// its own orbit. Same time span for every body, so a faster body leaves a
// longer wake: Kepler's second law, made visible.
export const WAKE = 2.4;
export function wake(i: number, t: number, span = WAKE) {
  const { orbit, phase } = CHARS[i];
  let d = '';
  for (let k = 0; k <= 8; k++) {
    const s = state(orbit, phase, t - (span * k) / 8);
    d += `${k ? 'L' : 'M'}${r2(s.x)} ${r2(s.y)}`;
  }
  return d;
}

// One character at time t (seconds): its disc's transform and its wake,
// a long faint path and a short one on top, so the wake fades behind it.
export function place(i: number, t: number) {
  const { orbit, phase } = CHARS[i];
  const s = state(orbit, phase, t);
  return { body: `translate(${r2(s.x)} ${r2(s.y)})`, far: wake(i, t), near: wake(i, t, WAKE / 2) };
}
