/** Arrows, Home and End move between a tablist's tabs and choose them; hidden tabs are skipped. */
export function tablistKeys(event: KeyboardEvent): void {
  const { key } = event;
  if (key !== 'ArrowLeft' && key !== 'ArrowRight' && key !== 'Home' && key !== 'End') return;
  const list = event.currentTarget as HTMLElement;
  const tabs = [...list.querySelectorAll<HTMLElement>('[role="tab"]')].filter(
    (tab) => !tab.hidden && getComputedStyle(tab).display !== 'none',
  );
  const at = tabs.indexOf(document.activeElement as HTMLElement);
  if (at < 0) return;
  event.preventDefault();
  const to = key === 'Home' ? 0 : key === 'End' ? tabs.length - 1 : (at + (key === 'ArrowRight' ? 1 : -1) + tabs.length) % tabs.length;
  tabs[to]!.focus();
  tabs[to]!.click();
}
