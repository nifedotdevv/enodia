// Hero animation: agents travel along their lanes; every CYCLE seconds
// ctx and rename bend towards each other, the conflict is flagged (amber
// tick and rings, a status-style line, and the status output flips to the
// next real read), then they ease apart.
//
// Only transforms and opacity change, on a small SVG layer of its own, at
// most 30 times a second. The page opens on the still frame (the conflict,
// flagged) and the loop picks up from that same moment once the page is
// idle. It stops while the hero is off-screen and never runs with reduced
// motion: the still frame stays. A Pause button stops it for good
// (WCAG 2.2.2), and it holds while the status output is pointed at or
// focused, so the text never changes under someone reading it.
import { C, BEND, CYCLE, START, STILL, TRIPS, beat, trip } from '../lib/graph';

const root = document.querySelector<HTMLElement>('[data-hero]');
const live = root?.querySelector<SVGSVGElement>('svg.live');

if (root && live) {
  const motion = matchMedia('(prefers-reduced-motion: no-preference)');
  const names = ['pair', 'theme', 'docs'] as const;
  const groups = Object.fromEntries(
    names.map((n) => [n, live.querySelector<SVGGElement>(`[data-agent="${n}"]`)!]),
  ) as Record<(typeof names)[number], SVGGElement>;
  const labels = Object.fromEntries(
    names.map((n) => [
      n,
      Array.from(groups[n].querySelectorAll<SVGGElement>('[data-label]')).map((el) => ({
        el,
        cx: el.dataset.cx,
        cy: el.dataset.cy,
      })),
    ]),
  ) as Record<(typeof names)[number], { el: SVGGElement; cx?: string; cy?: string }[]>;
  const bends = Array.from(live.querySelectorAll<SVGPathElement>('[data-bend]')).map((el) => ({
    el,
    bx: Number(el.dataset.bx),
  }));
  const shifts = Array.from(live.querySelectorAll<SVGGElement>('[data-shift]')).map((el) => ({
    el,
    dir: Number(el.dataset.dir),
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
  let paused = false; // by the Pause button
  let holding = false; // while the status output is pointed at or focused

  function place(name: (typeof names)[number], angle: number, opacity = 1) {
    groups[name].setAttribute('transform', `rotate(${angle.toFixed(2)} ${C.x} ${C.y})`);
    groups[name].style.opacity = opacity < 1 ? opacity.toFixed(2) : '';
    for (const l of labels[name]) {
      l.el.setAttribute('transform', `rotate(${(-angle).toFixed(2)} ${l.cx} ${l.cy})`);
    }
  }

  function bend(k: number) {
    if (k === lastBend) return;
    lastBend = k;
    for (const b of bends) {
      b.el.setAttribute('transform', `translate(${b.bx} 0) scale(${k.toFixed(3)} 1) translate(${-b.bx} 0)`);
    }
    for (const s of shifts) {
      s.el.setAttribute('transform', `translate(${(s.dir * BEND * k).toFixed(2)} 0)`);
    }
  }

  function flag(on: boolean) {
    if (on === flagged) return;
    flagged = on;
    root!.dataset.state = on ? 'conflict' : 'calm';
  }

  function render(t: number) {
    for (const name of names) {
      const { angle, opacity } = trip(name, t);
      place(name, angle, opacity);
    }
    const b = beat((t % TRIPS.pair.seconds) % CYCLE);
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
    if (raf || !ready || !onScreen || !motion.matches || paused || holding) return;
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

  const status = root.querySelector<HTMLElement>('[data-status]');
  const hold = (on: boolean) => {
    holding = on;
    if (on) stop();
    else start();
  };
  status?.addEventListener('pointerenter', () => hold(true));
  status?.addEventListener('pointerleave', () => hold(status.contains(document.activeElement)));
  status?.addEventListener('focusin', () => hold(true));
  status?.addEventListener('focusout', () => hold(status.matches(':hover')));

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
