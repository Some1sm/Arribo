/** One overlay (menu, popover, tooltip, dialog) open at a time. */

export interface Overlay {
  isOpen: () => boolean;
  close: () => void;
}

const overlays = new Map<string, Overlay>();

export const OverlayCoordinator = {
  /** Returns the unregister. */
  register(id: string, overlay: Overlay): () => void {
    if (!id) return () => {};
    overlays.set(id, overlay);
    return () => {
      if (overlays.get(id) === overlay) overlays.delete(id);
    };
  },
  unregister(id: string): void {
    overlays.delete(id);
  },
  dismissAll(exceptId: string | null = null): void {
    for (const [id, overlay] of overlays) {
      if (id === exceptId) continue;
      try { if (overlay.isOpen()) overlay.close(); } catch { /* one broken overlay must not keep the others open */ }
    }
  },
  hasOpen(exceptId: string | null = null): boolean {
    for (const [id, overlay] of overlays) {
      if (id === exceptId) continue;
      try { if (overlay.isOpen()) return true; } catch { /* as above */ }
    }
    return false;
  },
};
