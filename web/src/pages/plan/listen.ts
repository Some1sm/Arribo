/** Listeners that are removed together. */
export function listeners() {
  const offs: (() => void)[] = [];
  return {
    on<E extends Event = Event>(target: EventTarget | null | undefined, type: string, handler: (event: E) => void, passive = false): void {
      if (!target) return;
      const listener = handler as EventListener;
      target.addEventListener(type, listener, { passive });
      offs.push(() => target.removeEventListener(type, listener));
    },
    off(): void {
      for (const off of offs.splice(0)) off();
    },
  };
}
