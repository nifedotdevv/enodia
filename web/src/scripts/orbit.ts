import { CHARS, place } from '../lib/orbit';

const fig = document.querySelector<HTMLElement>('[data-orbit]');
if (fig) {
  const bodies = fig.querySelectorAll('[data-b]');
  const far = fig.querySelectorAll('[data-far]');
  const near = fig.querySelectorAll('[data-near]');
  const still = matchMedia('(prefers-reduced-motion: reduce)');
  let t = 0;
  let last = 0;
  let raf = 0;
  let seen = true;

  const draw = () => {
    for (let i = 0; i < CHARS.length; i++) {
      const p = place(i, t);
      bodies[i].setAttribute('transform', p.body);
      far[i].setAttribute('d', p.far);
      near[i].setAttribute('d', p.near);
    }
  };
  const tick = (now: number) => {
    raf = requestAnimationFrame(tick);
    if (now - last < 32) return;
    t += (now - last) / 1000;
    last = now;
    draw();
  };
  const sync = () => {
    const run = seen && !document.hidden && !still.matches;
    if (run && !raf) {
      last = performance.now();
      raf = requestAnimationFrame(tick);
    } else if (!run && raf) {
      cancelAnimationFrame(raf);
      raf = 0;
    }
  };

  new IntersectionObserver((e) => {
    seen = e[e.length - 1].isIntersecting;
    sync();
  }).observe(fig);
  document.addEventListener('visibilitychange', sync);
  still.addEventListener('change', sync);
  sync();
}
