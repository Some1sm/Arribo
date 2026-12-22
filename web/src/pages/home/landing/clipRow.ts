/**
 * The first row of chips (landing and line picker) is one line until expanded: what does not
 * fit is inert, hidden from assistive technology and marked.
 */

/** One read of every chip, then one write: no layout is forced twice. */
function clip(wrap: HTMLElement, row: HTMLElement): void {
  const pills = [...row.querySelectorAll<HTMLElement>('.pill')];
  const collapsed = wrap.classList.contains('has-toggle') && !wrap.classList.contains('is-expanded');
  const right = collapsed ? row.getBoundingClientRect() : null;
  const clipped = pills.map((pill) => {
    if (!right || !(right.width > 0)) return false;
    const rect = pill.getBoundingClientRect();
    return rect.width > 0 && rect.right > right.right + 1;
  });
  const focused = document.activeElement;
  pills.forEach((pill, i) => {
    pill.inert = clipped[i]!;
    pill.classList.toggle('is-clipped', clipped[i]!);
    if (clipped[i]) {
      pill.setAttribute('tabindex', '-1');
      pill.setAttribute('aria-hidden', 'true');
    } else {
      pill.removeAttribute('tabindex');
      pill.removeAttribute('aria-hidden');
    }
  });
  if (pills.some((pill, i) => clipped[i] && pill === focused)) {
    wrap.querySelector<HTMLElement>('.landing-op-row-toggle')?.focus({ preventScroll: true });
  }
}

/**
 * Measured by a ResizeObserver, after layout: no forced reflow, and changes of size (another
 * language, a narrower window, the view coming back) are caught too. Call `observe` when the
 * chips change and `stop` at the end.
 */
export function watchClippedRow(wrap: HTMLElement, row: HTMLElement): { observe: () => void; stop: () => void } {
  if (typeof ResizeObserver === 'undefined') return { observe: () => {}, stop: () => {} };
  const observer = new ResizeObserver(() => clip(wrap, row));
  const observe = () => {
    observer.disconnect();
    observer.observe(row);
    for (const pill of row.children) observer.observe(pill);
  };
  observe();
  return { observe, stop: () => observer.disconnect() };
}
