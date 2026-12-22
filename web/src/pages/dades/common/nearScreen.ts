import { createSignal, onSettled } from 'solid-js';

/** Turns true when the element given to `ref` comes near the screen, for code and data that can wait. */
export function createNearScreen() {
  const [near, setNear] = createSignal(false);
  let target: HTMLElement | undefined;
  onSettled(() => {
    if (!target || typeof IntersectionObserver !== 'function') {
      setNear(true);
      return undefined;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          observer.disconnect();
          setNear(true);
        }
      },
      { rootMargin: '200px' },
    );
    observer.observe(target);
    return () => observer.disconnect();
  });
  return { near, ref: (el: HTMLElement) => (target = el) };
}
