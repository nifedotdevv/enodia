// Hero animation: agent/rename and agent/ctx travel along their lanes,
// writing their trail of snapshots (real hashes from the gate demo) as
// they go. Every CYCLE seconds they bend towards each other, the conflict
// is flagged (amber tick and rings, and a line in enodia status's own
// format), then they ease apart.
//
// Only transforms and opacity change, on a small SVG layer of its own, at
// most 30 times a second. The page opens on the still frame (the conflict,
// flagged) and the loop picks up from that same moment once the page is
// idle. It stops while the hero is off-screen and never runs with reduced
// motion: the still frame stays. A Pause button stops it (WCAG 2.2.2).
import { C, BEND, CYCLE, START, STILL, beat, dotLook, trip } from '../lib/graph';

const root = document.querySelector<HTMLElement>('[data-hero]');
const live = root?.querySelector<SVGSVGElement>('svg.live');

if (root && live) {
  const motion = matchMedia('(prefers-reduced-motion: no-preference)');
  const pair = live.querySelector<SVGGElement>('[data-pair]')!;
  const labels = Array.from(pair.querySelectorAll<SVGGElement>('[data-label]')).map((el) => ({
    el,
    cx: el.dataset.cx,
    cy: el.dataset.cy,
  }));
  const bends = Array.from(pair.querySelectorAll<SVGPathElement>('[data-bend]')).map((el) => ({
    el,
    bx: Number(el.dataset.bx),
  }));
  const shifts = Array.from(pair.querySelectorAll<SVGGElement>('[data-shift]')).map((el) => ({
    el,
    dir: Number(el.dataset.dir),
  }));
  const dots = Array.from(live.querySelectorAll<SVGGElement>('[data-dot]')).map((el) => ({
    angle: Number(el.dataset.angle),
    dot: el.querySelector<SVGElement>('circle')!,
    label: el.querySelector<SVGElement>('text')!,
    last: '',
  }));

  const FRAME = 1000 / 30;
  let elapsed = START;
  let last = 0;
  let drawn = 0;
  let raf = 0;
  let ready = false;
  let onScreen = true;
  let flagged = true;
  let lastBend = STILL.bend;
  let paused = false;

  function place(angle: number, opacity: number) {
    pair.setAttribute('transform', `rotate(${angle.toFixed(2)} ${C.x} ${C.y})`);
    pair.style.opacity = opacity < 1 ? opacity.toFixed(2) : '';
    for (const l of labels) l.el.setAttribute('transform', `rotate(${(-angle).toFixed(2)} ${l.cx} ${l.cy})`);
    // The trail: dots appear as the agents pass them, then fade to a faint
    // mark. A new trip starts with a clean lane.
    for (const d of dots) {
      const look = dotLook(angle - d.angle);
      const key = `${look.dot.toFixed(2)} ${look.label.toFixed(2)}`;
      if (key === d.last) continue;
      d.last = key;
      d.dot.style.opacity = look.dot.toFixed(2);
      d.label.style.opacity = look.label.toFixed(2);
    }
  }

  function bend(k: number) {
    if (k === lastBend) return;
    lastBend = k;
    for (const b of bends) {
      b.el.setAttribute('transform', `translate(${b.bx} 0) scale(${k.toFixed(3)} 1) translate(${-b.bx} 0)`);
    }
    for (const s of shifts) s.el.setAttribute('transform', `translate(${(s.dir * BEND * k).toFixed(2)} 0)`);
  }

  function flag(on: boolean) {
    if (on === flagged) return;
    flagged = on;
    root!.dataset.state = on ? 'conflict' : 'calm';
  }

  function render(t: number) {
    const { angle, opacity } = trip(t);
    place(angle, opacity);
    const b = beat(t % CYCLE);
    bend(b.bend);
    flag(b.flagged);
  }

  function frame(now: number) {
    raf = requestAnimationFrame(frame);
    // Clamp the step so a long frame never jumps the story ahead.
    elapsed += Math.min(now - last, 100) / 1000;
    last = now;
    if (now - drawn < FRAME - 1) return;
    drawn = now;
    render(elapsed);
  }

  function start() {
    if (raf || !ready || !onScreen || !motion.matches || paused) return;
    last = performance.now();
    raf = requestAnimationFrame(frame);
  }

  function stop() {
    cancelAnimationFrame(raf);
    raf = 0;
  }

  new IntersectionObserver(
    (entries) => {
      onScreen = entries.some((e) => e.isIntersecting);
      if (onScreen) start();
      else stop();
    },
    { rootMargin: '64px' },
  ).observe(root);

  const button = root.querySelector<HTMLButtonElement>('[data-pause]');
  const buttonText = button?.querySelector<HTMLElement>('[data-pause-text]');
  const showButton = () => {
    if (button) button.hidden = !motion.matches;
  };
  button?.addEventListener('click', () => {
    paused = !paused;
    button.toggleAttribute('data-paused', paused);
    if (buttonText) buttonText.textContent = paused ? 'Play' : 'Pause';
    if (paused) stop();
    else start();
  });

  motion.addEventListener('change', () => {
    showButton();
    if (motion.matches) {
      start();
    } else {
      stop();
      elapsed = START;
      render(START);
    }
  });
  showButton();

  // Begin once the page has loaded and the main thread is quiet.
  const begin = () => {
    ready = true;
    start();
  };
  const whenIdle = () =>
    'requestIdleCallback' in window ? requestIdleCallback(begin, { timeout: 2000 }) : setTimeout(begin, 1000);
  if (document.readyState === 'complete') whenIdle();
  else addEventListener('load', whenIdle, { once: true });
}
