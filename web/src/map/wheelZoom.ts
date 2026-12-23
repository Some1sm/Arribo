/**
 * The mouse wheel on a map. Leaflet waits 40 ms, then plays a fixed 250 ms animation and throws away
 * the steps that arrive meanwhile. Here the zoom starts on the next frame, follows every step around
 * the pointer and comes to rest on a whole level, where the tiles are sharp.
 */
import L from 'leaflet';
import { prefersReducedMotion } from '../shared/settings';
import type { WheelTiles } from './wheelTiles';

/** Wheel travel of one zoom level: about one notch of a mouse. */
const PX_PER_LEVEL = 120;
/** No wheel for this long: the gesture is over and the zoom goes to a whole level. */
const REST_MS = 60;
/** How fast the zoom catches up with the wheel (time constant, ms). */
const EASE_MS = 50;
/** A whole level is reached in this time, instead of creeping into it: after one notch, after more in a row, and at rest. */
const ARRIVE_MS = { one: 115, more: 60, rest: 40 };
/** The map is only drawn sharp again once the wheel is quiet this long: once per turn, not once per notch. */
const QUIET_MS = 95;
/** From here on a gesture knows where it goes, and the tiles of that level are asked for. */
const AIM_MS = 35;
/** A long gesture gets sharp tiles on the way this often. */
const REDRAW_MS = 330;
/** Steps closer than this are one turn of the wheel, also when the map came to rest between them. */
const CHAIN_MS = 250;
const DONE = 0.004;

/** What Leaflet's own pinch zoom moves the map with. */
interface ZoomableMap {
  _stop: () => void;
  _moveStart: (zoomChanged: boolean, noMoveStart: boolean) => void;
  _move: (center: L.LatLng, zoom: number, data?: { pinch: boolean; round: boolean }) => void;
  _moveEnd: (zoomChanged: boolean) => void;
  _animatingZoom?: boolean;
  _onZoomTransitionEnd: () => void;
}

/** Levels a wheel event asks for; up is in. A pinch on a trackpad arrives as a wheel with Ctrl and small steps. */
export function wheelLevels(event: Pick<WheelEvent, 'deltaY' | 'deltaMode' | 'ctrlKey'>): number {
  // The unit before the distance: only then does Firefox tell a mouse (lines) from a trackpad (pixels).
  // In pixels a notch is a few lines of text, whose height depends on the page and the settings.
  const { deltaMode, deltaY } = event;
  // Three lines or six, by the system: a notch is a notch.
  if (deltaMode) return -Math.max(-1, Math.min(1, deltaMode === 1 ? deltaY / 3 : deltaY)) || 0;
  const levels = -deltaY / (event.ctrlKey && Math.abs(deltaY) < 50 ? PX_PER_LEVEL / 4 : PX_PER_LEVEL);
  return Math.max(-2, Math.min(2, levels));
}

/** The whole level a gesture ends on: the nearest one, but a clear turn of the wheel always counts. */
export function restLevel(start: number, goal: number): number {
  const near = Math.round(goal);
  if (near === Math.round(start) && Math.abs(goal - start) > 0.15) return goal > start ? Math.floor(start) + 1 : Math.ceil(start) - 1;
  return near;
}

/** Zooms `map` with the wheel; returns how to stop. The map's own `scrollWheelZoom` has to be off. */
export function followWheel(map: L.Map, tiles?: WheelTiles): () => void {
  const inner = map as unknown as ZoomableMap;
  const box = map.getContainer();
  let start = 0;
  let zoom = 0;
  let goal = 0;
  let frame = 0;
  let last = 0;
  /** Time of the first frame after the last wheel event; 0 while that frame is due. */
  let lastWheel = 0;
  let resting = false;
  /** When a whole level has to be reached; 0 while the goal is not one. */
  let due = 0;
  /** The step before came just now. */
  let chained = false;
  let lastStep = -Infinity;
  /** The place under the pointer stays under it. */
  let anchor: L.LatLng | null = null;
  let offset = L.point(0, 0);
  let starting = false;
  /** Asked once per gesture: where the pointer is needs a layout, and the setting a media query. */
  let still = false;
  let pointer: [number, number] = [NaN, NaN];
  /** When the gesture began, when its tiles were last drawn (0: never), and whether they were asked for. */
  let begun = 0;
  let drawn = 0;
  let aimed = false;
  let tileLevel = 0;

  const clamp = (z: number) => Math.max(map.getMinZoom(), Math.min(map.getMaxZoom(), z));

  /** The middle of the map at `level`, with the anchor under the pointer. */
  const centre = (level: number) => map.unproject(map.project(anchor!, level).subtract(offset), level);

  function show(level: number): void {
    zoom = level;
    inner._move(centre(zoom), zoom, { pinch: true, round: false });
  }

  function loadTiles(now: number): void {
    begun ||= now;
    const notches = Number.isInteger(goal);
    if (!aimed && now - begun >= AIM_MS) {
      aimed = true;
      // A swipe has not got far yet, but the next level is where it goes at least.
      const next = notches ? goal : clamp(goal > start ? Math.floor(start) + 1 : Math.ceil(start) - 1);
      tiles!.aim(centre(next), next);
    }
    const level = Math.round(zoom);
    if (level === tileLevel || now - (drawn || begun) < (notches || drawn ? REDRAW_MS : 0)) return;
    tileLevel = level;
    drawn = now;
    tiles!.draw(map.getCenter(), zoom);
  }

  function finish(): void {
    cancelAnimationFrame(frame);
    frame = 0;
    if (!anchor) return;
    show(goal);
    tiles?.draw(map.getCenter(), goal);
    tiles?.end();
    anchor = null;
    inner._moveEnd(true);
  }

  function tick(now: number): void {
    const dt = last ? Math.min(50, Math.max(1, now - last)) : 1000 / 60;
    last = now;
    lastWheel ||= now;
    if (!resting && now - lastWheel > REST_MS) {
      resting = true;
      goal = clamp(restLevel(start, goal));
    }
    const left = goal - zoom;
    if (resting && Math.abs(left) < DONE && now - lastWheel >= QUIET_MS) return finish();
    if (Math.abs(left) >= DONE) {
      if (Number.isInteger(goal)) due ||= now + ARRIVE_MS[resting ? 'rest' : chained ? 'more' : 'one'];
      const share = Math.max(1 - Math.exp(-dt / EASE_MS), due ? dt / Math.max(dt, due - now + dt) : 0);
      show(still || share >= 1 ? goal : zoom + left * share);
    }
    if (tiles) loadTiles(now);
    frame = requestAnimationFrame(tick);
  }

  function onWheel(event: WheelEvent): void {
    event.preventDefault();
    event.stopPropagation();
    const levels = wheelLevels(event);
    if (!levels) return;
    const size = map.getSize();
    if (!size.x || !size.y) return;
    if (!anchor) {
      // A zoom of the buttons or a flight still under way ends where it was going.
      if (inner._animatingZoom) inner._onZoomTransitionEnd();
      inner._stop();
      start = zoom = goal = map.getZoom();
      if (clamp(goal + levels) === goal) return;
    }
    chained = event.timeStamp - lastStep < CHAIN_MS;
    lastStep = event.timeStamp;
    if (!anchor || event.clientX !== pointer[0] || event.clientY !== pointer[1]) {
      const first = !anchor;
      const at = map.mouseEventToContainerPoint(event);
      pointer = [event.clientX, event.clientY];
      offset = at.subtract(size.divideBy(2));
      anchor = map.containerPointToLatLng(at);
      if (first) {
        starting = true;
        inner._moveStart(true, false);
        starting = false;
        last = begun = drawn = 0;
        aimed = false;
        still = prefersReducedMotion();
        tileLevel = Math.round(start);
        tiles?.begin();
        frame = requestAnimationFrame(tick);
      }
    }
    resting = false;
    due = 0;
    lastWheel = 0;
    goal = clamp(goal + levels);
  }

  /** Forgets the gesture and leaves the map to whoever moves it now. */
  function drop(): void {
    cancelAnimationFrame(frame);
    frame = 0;
    if (anchor) tiles?.end();
    anchor = null;
  }
  const yieldTo = () => { if (!starting) drop(); };
  // A press settles the zoom first: a drag starts from a whole level.
  const settle = () => {
    if (!anchor) return;
    goal = clamp(Math.round(zoom));
    finish();
  };
  map.on('movestart', yieldTo);
  box.addEventListener('wheel', onWheel, { passive: false });
  box.addEventListener('pointerdown', settle, { capture: true });
  return () => {
    drop();
    map.off('movestart', yieldTo);
    box.removeEventListener('wheel', onWheel);
    box.removeEventListener('pointerdown', settle, { capture: true });
  };
}
