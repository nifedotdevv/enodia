// Page behaviour: copy buttons, tabs, the terminal cursor's focus state,
// and the How it works steps. Everything works from the markup alone; this
// only adds behaviour on top.

const announcer = document.getElementById('announce');

function say(text: string) {
  if (!announcer) return;
  announcer.textContent = '';
  // A fresh text node after a tick makes screen readers announce repeats.
  window.setTimeout(() => (announcer.textContent = text), 50);
}

async function writeClipboard(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    // The fallback copies from a hidden textarea, which takes focus;
    // give it back so keyboard users stay on the button they pressed.
    const back = document.activeElement as HTMLElement | null;
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.append(area);
    area.select();
    let ok = false;
    try {
      ok = document.execCommand('copy');
    } catch {
      ok = false;
    }
    area.remove();
    back?.focus({ preventScroll: true });
    return ok;
  }
}

// Copy buttons: [data-copy] holds the exact text; the `$` prompts are not in it.
const timers = new WeakMap<HTMLElement, number>();
document.addEventListener('click', async (event) => {
  const button = (event.target as Element | null)?.closest<HTMLButtonElement>('[data-copy]');
  if (!button) return;
  const ok = await writeClipboard(button.dataset.copy ?? '');
  const label = button.querySelector<HTMLElement>('[data-copy-text]');
  const term = button.closest<HTMLElement>('[data-term]');
  const echo = term?.querySelector<HTMLElement>('[data-echo]');
  say(ok ? 'Copied to clipboard.' : 'Copy failed. Select the command and copy it by hand.');
  if (label) label.textContent = ok ? 'Copied' : 'Copy failed';
  if (echo) echo.textContent = ok ? '# copied' : '# copy failed: select the command and copy it';
  term?.setAttribute('data-copied', ok ? 'ok' : 'failed');
  window.clearTimeout(timers.get(button));
  timers.set(
    button,
    window.setTimeout(
      () => {
        if (label) label.textContent = 'Copy';
        term?.removeAttribute('data-copied');
      },
      ok ? 2000 : 5000,
    ),
  );
});

// The cursor goes hollow while the window is not focused, as a terminal's does.
const html = document.documentElement;
window.addEventListener('blur', () => html.classList.add('window-blurred'));
window.addEventListener('focus', () => html.classList.remove('window-blurred'));
if (!document.hasFocus()) html.classList.add('window-blurred');

// Tabs (WAI-ARIA pattern, automatic activation). Without JS the tab list
// is not shown and every panel is (see the html.js rules in the CSS).
for (const list of document.querySelectorAll<HTMLElement>('[role="tablist"]')) {
  const tabs = Array.from(list.querySelectorAll<HTMLButtonElement>('[role="tab"]'));
  const panels = tabs.map((t) => document.getElementById(t.getAttribute('aria-controls') ?? ''));

  const select = (index: number, focus: boolean) => {
    tabs.forEach((tab, i) => {
      const on = i === index;
      tab.setAttribute('aria-selected', String(on));
      tab.tabIndex = on ? 0 : -1;
      panels[i]?.toggleAttribute('hidden', !on);
    });
    if (focus) tabs[index].focus();
  };

  tabs.forEach((tab, i) => {
    tab.addEventListener('click', () => select(i, false));
    tab.addEventListener('keydown', (e) => {
      const n = tabs.length;
      // Both arrow pairs work: the FAQ topics are a column on wide screens
      // and a row on phones.
      const keys: Record<string, number> = {
        ArrowRight: i + 1,
        ArrowDown: i + 1,
        ArrowLeft: i - 1,
        ArrowUp: i - 1,
        Home: 0,
        End: n - 1,
      };
      const next = keys[e.key];
      if (next === undefined) return;
      e.preventDefault();
      select((next + n) % n, true);
    });
  });

  select(Math.max(0, tabs.findIndex((t) => t.getAttribute('aria-selected') === 'true')), false);
}

// Figures that play once when they first scroll into view (the status
// history fanning out, How it works' check). Without JS or with reduced
// motion they simply show their final state.
const reveals = document.querySelectorAll<HTMLElement>('[data-reveal]');
if (reveals.length && matchMedia('(prefers-reduced-motion: no-preference)').matches) {
  const observer = new IntersectionObserver(
    (entries) => {
      for (const e of entries) {
        if (!e.isIntersecting) continue;
        e.target.classList.add('revealed');
        observer.unobserve(e.target);
      }
    },
    { threshold: 0.25 },
  );
  for (const el of reveals) {
    el.classList.add('will-reveal');
    observer.observe(el);
  }
}

// Raw data on demand. An element with data-raw="<id>" (a lane of the git
// graph, a status line, the merge-tree node) shows the panel with that id:
// while a mouse points at it (next to the pointer), while it has keyboard
// focus (next to it), and pinned after a tap, click, Enter or Space until
// Escape or a tap elsewhere. The panel is also the trigger's accessible
// description, so screen readers get it without opening anything.
type Open = { trigger: Element; panel: HTMLElement; pinned: boolean };
let open: Open | null = null;

function rawPoint(trigger: Element): { x: number; y: number } {
  const ax = (trigger as HTMLElement).dataset.ax;
  if (trigger instanceof SVGGraphicsElement && ax !== undefined) {
    const svg = trigger.ownerSVGElement!;
    const p = svg.createSVGPoint();
    p.x = Number(ax);
    p.y = Number((trigger as unknown as HTMLElement).dataset.ay);
    const q = p.matrixTransform(svg.getScreenCTM()!);
    return { x: q.x, y: q.y };
  }
  const r = trigger.getBoundingClientRect();
  return { x: r.left + Math.min(24, r.width / 2), y: r.bottom - 6 };
}

function showRaw(trigger: Element, pinned: boolean, at?: { x: number; y: number }) {
  const panel = document.getElementById((trigger as HTMLElement).dataset.raw ?? '');
  const scope = trigger.closest<HTMLElement>('[data-raw-scope]');
  if (!panel || !scope) return;
  if (open && open.panel !== panel) hideRaw();
  panel.hidden = false;
  trigger.setAttribute('aria-expanded', 'true');
  open = { trigger, panel, pinned };

  // Below and right of the point, kept inside the window.
  const { x, y } = at ?? rawPoint(trigger);
  const s = scope.getBoundingClientRect();
  const w = panel.offsetWidth;
  const h = panel.offsetHeight;
  const vw = document.documentElement.clientWidth;
  let left = Math.min(x + 14, vw - w - 12);
  left = Math.max(12, left);
  let top = y + 14;
  if (top + h > innerHeight - 8 && y - 14 - h > 8) top = y - 14 - h;
  panel.style.left = `${Math.round(left - s.left)}px`;
  panel.style.top = `${Math.round(top - s.top)}px`;
}

function hideRaw() {
  if (!open) return;
  open.panel.hidden = true;
  open.trigger.setAttribute('aria-expanded', 'false');
  open = null;
}

for (const t of document.querySelectorAll<HTMLElement | SVGElement>('[data-raw]')) {
  const mine = () => open?.trigger === t;
  t.addEventListener('pointerenter', (e) => {
    if (e.pointerType === 'mouse' && !open?.pinned) showRaw(t, false, { x: e.clientX, y: e.clientY });
  });
  t.addEventListener('pointermove', (e) => {
    if (e.pointerType === 'mouse' && mine() && !open!.pinned) showRaw(t, false, { x: e.clientX, y: e.clientY });
  });
  t.addEventListener('pointerleave', (e) => {
    if (e.pointerType === 'mouse' && mine() && !open!.pinned) hideRaw();
  });
  t.addEventListener('focus', () => {
    if (t.matches(':focus-visible') && !mine()) showRaw(t, false);
  });
  t.addEventListener('blur', () => {
    if (mine()) hideRaw();
  });
  t.addEventListener('click', (e) => {
    if (mine() && open!.pinned) hideRaw();
    else showRaw(t, true, e.detail ? { x: e.clientX, y: e.clientY } : undefined);
  });
  // An SVG lane is a button by role: give it a button's keys.
  if (!(t instanceof HTMLButtonElement)) {
    t.addEventListener('keydown', (e) => {
      if (e.key !== 'Enter' && e.key !== ' ') return;
      e.preventDefault();
      if (mine() && open!.pinned) hideRaw();
      else showRaw(t, true);
    });
  }
}
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') hideRaw();
});
document.addEventListener('pointerdown', (e) => {
  if (open?.pinned && !open.trigger.contains(e.target as Node) && !open.panel.contains(e.target as Node)) hideRaw();
});
