/**
 * The vehicle chips of the diagram. Vehicles move several times a minute, so this works on the
 * DOM directly: a chip is one element for as long as its vehicle is shown. A chip that did not
 * move is left alone; one that did is moved, and keeps the focus it had.
 */
import type { Vehicle } from '../../../../shared/api/line';
import { formatCoordAttr, pickCoord } from '../../../../shared/coords';
import { t } from '../../../../shared/i18n/runtime';
import { allEstimatedVehicles, busNumber, formatFriendlyBusLabel, isEstimatedVehicle, isPredictedPosition } from '../../../../shared/vehicles';

export type ChipMode = 'docked' | 'in-transit';

export interface ChipView {
  vehicleId: string;
  /** The number on the chip; '' when the operator gives none. */
  number: string;
  mode: ChipMode;
  delayClass: 'delay-neutral' | 'delay-late' | 'delay-warning' | 'delay-on-time';
  badge: string;
  /** Timetable-only: the planned departure replaces the number outside nerd mode. */
  friendly: string | null;
  speed: { text: string; nerdOnly: boolean } | null;
  eco: string;
  shareTitle: string;
  lat: string;
  lon: string;
}

const BUS_SVG = '<svg class="canonical-bus-icon" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3"/><path d="M9.3 17.5h5.4"/><path d="M2 11.6h20"/><path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4"/><circle cx="7" cy="17.5" r="2.3"/><circle cx="17" cy="17.5" r="2.3"/></svg>';
const SHARE_SVG = '<svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>';

export function chipView(v: Vehicle, mode: ChipMode): ChipView {
  const synth = isEstimatedVehicle(v);
  const delay = v.delayMins ?? null;
  const speed = v.speedKmh ? Math.round(v.speedKmh) : null;
  return {
    vehicleId: String(v.vehicleId ?? ''),
    number: busNumber(v),
    mode,
    delayClass: delay === null ? 'delay-neutral' : delay > 3 ? 'delay-late' : delay > 0 ? 'delay-warning' : 'delay-on-time',
    badge: delay === null
      ? t(v.isRealTime ? 'map.popup.statusLive' : 'map.popup.statusEstimated')
      : String(v['delayBadgeText'] || (delay > 0 ? `+${delay} min` : t('timeline.onTime'))),
    friendly: synth ? formatFriendlyBusLabel(v) : null,
    speed: mode === 'docked' ? null
      : synth ? (speed ? { text: `~${speed} km/h`, nerdOnly: true } : null)
        : { text: speed ? `${speed} km/h` : t('timeline.inTransit'), nerdOnly: false },
    eco: String(v['propulsionBadge'] || (v['isHybrid'] || v['propulsion'] === 'hybrid' ? t('timeline.hybridEco') : '')),
    shareTitle: synth ? t('timeline.sharePlannedTitle') : busNumber(v) ? t('timeline.shareTitle', { id: busNumber(v) }) : t('timeline.shareTitleNoId'),
    lat: formatCoordAttr(pickCoord(v, 'latitude', 'lat')),
    lon: formatCoordAttr(pickCoord(v, 'longitude', 'lon')),
  };
}

function el(tag: string, className: string, text?: string): HTMLElement {
  const node = document.createElement(tag);
  node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

interface Chip {
  root: HTMLElement;
  main: HTMLElement;
  share: HTMLElement;
  /** What is drawn now, without the position, which only changes two attributes. */
  drawn: string;
}

function newChip(): Chip {
  const root = el('div', 'schematic-bus-chip');
  const main = el('button', 'schematic-bus-chip-main') as HTMLButtonElement;
  main.type = 'button';
  const share = el('button', 'btn-share-bus') as HTMLButtonElement;
  share.type = 'button';
  share.innerHTML = SHARE_SVG;
  root.append(main, share);
  return { root, main, share, drawn: '' };
}

function draw(chip: Chip, view: ChipView): void {
  for (const node of [chip.root, chip.main]) {
    node.dataset['vehicleId'] = view.vehicleId;
    node.dataset['lat'] = view.lat;
    node.dataset['lon'] = view.lon;
  }
  const drawn = JSON.stringify({ ...view, lat: '', lon: '' });
  const title = t('timeline.centreBusTitle');
  if (chip.drawn === drawn && chip.main.title === title) return;
  chip.drawn = drawn;
  // Single classes: a shared-link highlight on the chip stays.
  chip.root.classList.remove('docked', 'in-transit', 'delay-neutral', 'delay-late', 'delay-warning', 'delay-on-time');
  chip.root.classList.add(view.mode, view.delayClass);
  chip.main.title = title;
  const parts: HTMLElement[] = [view.mode === 'in-transit' ? el('span', 'schematic-transit-arrow', '↓') : el('span', 'schematic-bus-pulse-dot')];
  if (view.friendly === null) parts.push(el('strong', 'schematic-bus-id', view.number ? `#${view.number}` : 'Bus'));
  else {
    parts.push(el('strong', 'schematic-bus-id schematic-friendly-id', view.friendly));
    if (view.number) parts.push(el('strong', 'schematic-bus-id nerd-only', `#${view.number}`));
  }
  if (view.speed) parts.push(el('span', view.speed.nerdOnly ? 'schematic-bus-speed nerd-only' : 'schematic-bus-speed', view.speed.text));
  parts.push(el('span', 'schematic-bus-badge', view.badge));
  if (view.eco) parts.push(el('span', 'schematic-bus-eco is-hybrid', view.eco));
  chip.main.replaceChildren(...parts);
  chip.share.dataset['shareBus'] = view.vehicleId;
  chip.share.title = view.shareTitle;
  chip.share.setAttribute('aria-label', view.shareTitle);
}

/** Puts `views` into their slots, reusing the chips of `known` (kept by the caller). */
export function createChipLayer() {
  const known = new Map<string, Chip>();
  return (slots: ReadonlyMap<HTMLElement, readonly ChipView[]>): void => {
    const seen = new Map<string, number>();
    const used = new Set<Chip>();
    for (const [slot, views] of slots) {
      views.forEach((view, position) => {
        const nth = seen.get(view.vehicleId) ?? 0;
        seen.set(view.vehicleId, nth + 1);
        const key = `${view.vehicleId}#${nth}`;
        let chip = known.get(key);
        if (!chip) known.set(key, (chip = newChip()));
        draw(chip, view);
        used.add(chip);
        const there = slot.children[position] ?? null;
        if (there === chip.root) return;
        const focused = chip.root.contains(document.activeElement) ? (document.activeElement as HTMLElement) : null;
        slot.insertBefore(chip.root, there);
        focused?.focus({ preventScroll: true });
      });
    }
    for (const [key, chip] of known) {
      if (used.has(chip)) continue;
      chip.root.remove();
      known.delete(key);
    }
  };
}

/** "3 busos actius"; "posicions estimades" when all are placed by predictions, and
 *  "previstos (sense GPS)" when none of them is measured. */
export function drawCount(node: HTMLElement, vehicles: readonly Vehicle[]): void {
  const estimated = allEstimatedVehicles(vehicles);
  const n = vehicles.length;
  const kind = !estimated ? 'active' : vehicles.every((v) => isPredictedPosition(v.positionSource)) ? 'pred' : 'est';
  const key = `timeline.${kind}${n === 1 ? 'One' : 'Many'}` as const;
  const text = ` ${t(key, { n })}`;
  node.classList.toggle('is-estimated', estimated);
  if (!node.firstElementChild) {
    node.innerHTML = BUS_SVG;
    node.append('');
  }
  if (node.lastChild!.textContent !== text) node.lastChild!.textContent = text;
}
