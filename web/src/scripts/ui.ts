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

// How it works: the open step highlights its part of the picture.
const steps = document.querySelector<HTMLElement>('[data-steps]');
const picture = document.querySelector<HTMLElement>('[data-picture]');
if (steps && picture) {
  const sync = () => {
    const open = steps.querySelector<HTMLDetailsElement>('details[open]');
    picture.dataset.step = open?.dataset.step ?? 'none';
  };
  steps.addEventListener('toggle', sync, true);
  sync();

  // Draw the lines once, when the picture first scrolls into view.
  if (matchMedia('(prefers-reduced-motion: no-preference)').matches) {
    picture.classList.add('will-draw');
    new IntersectionObserver(
      (entries, observer) => {
        if (entries.some((e) => e.isIntersecting)) {
          picture.classList.add('drawn');
          observer.disconnect();
        }
      },
      { threshold: 0.2 },
    ).observe(picture);
  }
}
