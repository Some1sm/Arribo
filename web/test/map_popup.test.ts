import { describe, expect, it, vi } from 'vitest';
import { bindMapPopupHandlers, refreshMarkerPopup } from '../src/shared/a11y/mapPopup';

describe('map popup', () => {
  it('wires the share button once and passes other clicks on', () => {
    document.body.innerHTML = '<div><button data-share-vehicle="71" data-share-line="3"><span>share</span></button><p>x</p></div>';
    const root = document.querySelector('div')!;
    const share = vi.fn();
    const click = vi.fn();
    expect(bindMapPopupHandlers({ getElement: () => root }, { share, click })).toBe(true);
    expect(bindMapPopupHandlers(root, { share, click })).toBe(false);
    root.querySelector('span')!.click();
    expect(share).toHaveBeenCalledTimes(1);
    expect(share).toHaveBeenCalledWith('71', '3');
    expect(click).not.toHaveBeenCalled();
    root.querySelector('p')!.click();
    expect(click).toHaveBeenCalledTimes(1);
  });

  it('redraws an open popup without closing its notice or losing the focus', () => {
    const root = document.body.appendChild(document.createElement('div'));
    let open = true;
    const marker = {
      isPopupOpen: () => open,
      getPopup: () => ({ getElement: () => root }),
      setPopupContent: (html: string) => { root.innerHTML = html; },
    };
    const build = vi.fn(({ ghostNoticeOpen }: { ghostNoticeOpen: boolean }) =>
      `<button data-toggle-ghost-notice aria-expanded="${ghostNoticeOpen}">?</button>`);
    root.innerHTML = '<button data-toggle-ghost-notice aria-expanded="true">?</button>';
    root.querySelector('button')!.focus();
    expect(refreshMarkerPopup(marker, build)).toBe(true);
    expect(build).toHaveBeenLastCalledWith({ ghostNoticeOpen: true });
    expect(document.activeElement).toBe(root.querySelector('button'));
    open = false;
    expect(refreshMarkerPopup(marker, build)).toBe(false);
  });
});
