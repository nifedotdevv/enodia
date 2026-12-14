// The hero's motion: the run's snapshots and commits, with round icons
// between them, travelling the ring. Every 12 s the first check's two
// snapshots turn amber for 3 s.
//
// Every traveller is a point on one circular orbit along the ring's band.
// Bodies on the same circular orbit move at the same constant speed, so the
// travellers keep their spacing and never meet. A frame writes transforms and
// opacity only; every layout read happens in measure().

type Box = { l: number; t: number; r: number; b: number };

const hero = document.querySelector<HTMLElement>('[data-hero]');

if (hero) {
  const travelers = Array.from(hero.querySelectorAll<HTMLElement>('[data-traveler]')).map((el) => ({
    el,
    trail: el.querySelector<HTMLElement>('.trail'),
    face: el.querySelector<HTMLElement>('.face')!,
    start: Number(el.dataset.start),
    conflict: el.dataset.conflict === 'true',
    hw: 0, // the face's half width, measured once after layout
    hh: 0,
    tail: 0,
  }));
  const reduceMotion = matchMedia('(prefers-reduced-motion: reduce)');

  // The orbit in viewBox units: the ring's centre, and a radius in the outer
  // half of its band (790 to 930), the half its gradient lights. One lap
  // takes LAP seconds.
  const RING = { cx: 1560, cy: 910, r: 890 };
  const LAP = 48;
  // With reduced motion the hero shows one still frame: this moment, when
  // the first check's two snapshots are both on the ring, in amber.
  const STILL = 7.5;
  const CLEAR = 48; // a traveller is fully visible this far (px) from content

  let elapsed = 0;
  let previous = 0;
  let frame = 0;
  let onScreen = true;
  let alert: boolean | null = null;

  // Where the ring's viewBox sits in the hero. No travellers on phones: there
  // the arc lies in the nav's corner (the motion layer is hidden in CSS).
  function geometry() {
    const arc = hero!.querySelector<SVGSVGElement>('.arc-desktop');
    const matrix = arc?.getScreenCTM();
    if (!matrix || hero!.clientWidth < 768) return null;
    const box = hero!.getBoundingClientRect();
    return { scale: Math.hypot(matrix.a, matrix.b), x: matrix.e - box.left, y: matrix.f - box.top };
  }

  // What the travellers give way to: the nav, the copy, the button and the
  // metrics, in hero coordinates. Text is measured by its line boxes, not its
  // (wider) block. The hero's edges count too, so a
  // traveller fades in and out instead of being cut off.
  let geo: ReturnType<typeof geometry> = null;
  let keepOut: Box[] = [];
  let width = 0;
  let bottom = 0;
  function measure() {
    geo = geometry();
    const origin = hero!.getBoundingClientRect();
    width = origin.width;
    bottom = origin.height;
    const boxes: DOMRect[] = [];
    // The text itself, line by line. An element's own box would keep the
    // travellers off empty space: each headline line is a block as wide as
    // the copy's column.
    const lines = (el: Element) => {
      const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        const range = document.createRange();
        range.selectNodeContents(node);
        boxes.push(...Array.from(range.getClientRects()));
      }
    };
    document.querySelectorAll('.site-nav a, .site-nav summary').forEach((el) => boxes.push(el.getBoundingClientRect()));
    hero!.querySelectorAll('h1, .intro, .metric').forEach(lines);
    hero!.querySelectorAll('.primary').forEach((el) => boxes.push(el.getBoundingClientRect()));
    keepOut = boxes
      .filter((b) => b.width && b.height)
      .map((b) => ({ l: b.left - origin.left, t: b.top - origin.top, r: b.right - origin.left, b: b.bottom - origin.top }));
    for (const t of travelers) {
      t.hw = t.face.offsetWidth / 2;
      t.hh = t.face.offsetHeight / 2;
      if (t.trail) t.tail = t.trail.offsetWidth - 20;
    }
  }
  // Distance from a box centred on (x, y) to the nearest thing to give way to.
  function gap(x: number, y: number, hw: number, hh: number) {
    let d = Math.min(x - hw, y - hh, width - (x + hw), bottom - (y + hh));
    for (const k of keepOut) {
      const dx = Math.max(k.l - (x + hw), 0, x - hw - k.r);
      const dy = Math.max(k.t - (y + hh), 0, y - hh - k.b);
      d = Math.min(d, Math.hypot(dx, dy));
    }
    return d;
  }

  function draw(time: number) {
    if (!geo) return;
    const { scale, x: ox, y: oy } = geo;
    const k = Math.min(1, scale);
    for (const t of travelers) {
      const a = ((t.start - (360 * time) / LAP) * Math.PI) / 180;
      const x = (RING.cx + RING.r * Math.cos(a)) * scale + ox;
      const y = (RING.cy + RING.r * Math.sin(a)) * scale + oy;
      // The plume follows the icon's tangent, trailing back along the orbit.
      const back = Math.atan2(Math.cos(a), -Math.sin(a));
      const tail = t.tail * k;
      const g = t.trail
        ? Math.min(gap(x, y, t.hw, t.hh), gap(x + tail * Math.cos(back), y + tail * Math.sin(back), 8, 8) + 16)
        : gap(x, y, t.hw, t.hh);
      t.el.style.transform = `translate3d(${x.toFixed(1)}px, ${y.toFixed(1)}px, 0)`;
      if (t.trail) t.trail.style.transform = `rotate(${((back * 180) / Math.PI).toFixed(1)}deg) scaleX(${k.toFixed(3)})`;
      t.el.style.opacity = Math.max(0, Math.min(1, g / CLEAR)).toFixed(2);
    }
  }

  // The first check's two snapshots turn amber while that result is in view.
  function setAlert(on: boolean) {
    if (alert === on) return;
    alert = on;
    for (const t of travelers) {
      if (t.conflict && on) t.el.dataset.alert = 'true';
      else delete t.el.dataset.alert;
    }
  }

  function tick(now: number) {
    // A long gap between frames never makes the travellers jump.
    elapsed += Math.min(now - previous, 100) / 1000;
    previous = now;
    draw(elapsed);
    const phase = elapsed % 12;
    setAlert(phase >= 6 && phase < 9);
    frame = requestAnimationFrame(tick);
  }

  function stop() {
    if (frame) cancelAnimationFrame(frame);
    frame = 0;
  }

  // Runs only while the hero is on screen, the tab is visible and motion is
  // allowed.
  function sync() {
    if (reduceMotion.matches) {
      stop();
      elapsed = STILL;
      draw(STILL);
      setAlert(true);
      return;
    }
    if (!onScreen || document.hidden) {
      stop();
      return;
    }
    if (!frame) {
      previous = performance.now();
      frame = requestAnimationFrame(tick);
    }
  }

  // Measure when the browser has laid the page out anyway: the resize
  // observer's first call comes right after the first layout (reading layout
  // here at startup would force that layout early, in one long task). Then
  // again once the fonts are in, after the entrance animation has moved the
  // copy into place, and on every resize. Until the first measure the
  // travellers stay invisible.
  function remeasure() {
    measure();
    if (!frame) draw(elapsed);
  }
  new ResizeObserver(remeasure).observe(hero);
  document.fonts?.ready.then(() => requestAnimationFrame(remeasure));
  window.setTimeout(() => requestAnimationFrame(remeasure), 1200);

  if (reduceMotion.matches) elapsed = STILL;
  setAlert(reduceMotion.matches);
  hero.dataset.entered = 'true';
  reduceMotion.addEventListener('change', sync);
  document.addEventListener('visibilitychange', sync);
  new IntersectionObserver((entries) => {
    onScreen = entries.some((e) => e.isIntersecting);
    sync();
  }).observe(hero);
  sync();
}
