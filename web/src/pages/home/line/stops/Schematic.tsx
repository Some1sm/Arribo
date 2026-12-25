/**
 * The line as a thermometer: one direction or both, every stop with its vehicles beside it.
 * The stops are Solid rows that stay in place from refresh to refresh; the vehicles are put
 * between them by `chips.ts`.
 */
import { createEffect, createMemo, For, onSettled, Show, untrack } from 'solid-js';
import { stopId, type LineStop } from '../../../../shared/api/line';
import { contrastInk } from '../../../../shared/colors';
import { parseCoordPair } from '../../../../shared/coords';
import { lang, t } from '../../../../shared/i18n/runtime';
import { inspectStop } from '../../state/dialogs';
import { lineView, lineViewNow, onVehicles, savedTargetStopId, vehiclesNow, type LineView } from '../../state/line';
import { setDirection } from '../../state/route';
import { focusVehicle, shareVehicle } from '../../state/vehicleActions';
import { chipView, createChipLayer, drawCount, type ChipView } from './chips';
import { assignToDirections, placeVehicles, stopPoints } from './placement';
import { closedBefore, ClosedStation, LooseClosedStops } from './ClosedStops';
import { bothDirections, hubAt, isTargetStop, matchesInSchematic, rowId, type StopGroup } from './stops';
import { held } from '../../../../shared/ui/held';

interface Model {
  view: LineView;
  both: boolean;
  groups: readonly StopGroup[];
  color: string;
  secondary: string;
}

function model(view: LineView | null): Model | null {
  if (!view) return null;
  const { data, direction } = view;
  const both = bothDirections(data, direction, { primaryDirId: '0', secondaryDirId: '1' });
  return {
    view,
    both: Boolean(both),
    groups: both ?? [{
      dirId: String(data.direction ?? direction),
      name: String(data['directionName'] || t('timeline.routeFallback')),
      stops: data.stops ?? [],
    }],
    color: String(data['lineColor'] || data.color || '#009485'),
    secondary: String(data.secondaryColor || '#38bdf8'),
  };
}

export function scrollToSection(event: Event): void {
  const id = (event.target as Element).closest<HTMLElement>('.btn-dir-jump')?.dataset['dirTarget'];
  if (id) document.getElementById(id)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
}

export function Schematic(props: { shown: boolean; query: string }) {
  const current = createMemo(() => model(lineView()));
  const line = held(current);
  const drawChips = createChipLayer();
  let box!: HTMLDivElement;
  let drawn: Model | null = null;

  function placeAll(): void {
    const m = drawn;
    if (!m || m.view !== lineViewNow()) return;
    const vehicles = vehiclesNow();
    const header = box.querySelector<HTMLElement>('.schematic-header-summary .schematic-bus-active-count');
    if (header) drawCount(header, vehicles);
    const assigned = m.both ? assignToDirections(m.groups, vehicles) : null;
    const sections = box.querySelectorAll('.schematic-dir-section');
    const slots = new Map<HTMLElement, ChipView[]>();
    m.groups.forEach((group, i) => {
      const section = sections[i];
      if (!section) return;
      const own = assigned ? assigned.byDir[i]! : vehicles;
      const count = section.querySelector<HTMLElement>('.stops-dir-header .schematic-bus-active-count');
      if (count) drawCount(count, own);
      const placed = placeVehicles(group.stops.length, own, stopPoints(group.stops), assigned?.matches);
      const fill = (selector: string, by: typeof placed.docked, mode: 'docked' | 'in-transit') => {
        if (!by.size) return;
        const nodes = section.querySelectorAll<HTMLElement>(selector);
        for (const [index, list] of by) {
          const slot = nodes[index];
          if (slot) slots.set(slot, list.map((v) => chipView(v, mode)));
        }
      };
      fill('.schematic-docked-buses-container', placed.docked, 'docked');
      fill('.schematic-segment-buses', placed.transit, 'in-transit');
    });
    drawChips(slots);
  }

  createEffect(
    () => [current(), lang()] as const,
    ([next]) => {
      drawn = next;
      // The language is tracked above; the chips read it outside Solid.
      untrack(placeAll);
    },
  );
  onSettled(() => onVehicles(placeAll));

  function click(event: MouseEvent): void {
    const target = event.target as Element;
    const share = target.closest<HTMLElement>('[data-share-bus]');
    if (share) return shareVehicle(share.dataset['shareBus'] ?? '');
    const chip = target.closest<HTMLElement>('.schematic-bus-chip');
    if (chip) {
      const coords = parseCoordPair(chip.dataset['lat'], chip.dataset['lon']);
      if (coords) focusVehicle({ vehicleId: chip.dataset['vehicleId'], coords });
      return;
    }
    const filter = target.closest<HTMLElement>('.btn-select-dir-view');
    if (filter) return setDirection(filter.dataset['dirId'] ?? '');
    if (target.closest('.btn-dir-jump')) return scrollToSection(event);
    const station = target.closest<HTMLElement>('.schematic-station-item');
    const id = station?.dataset['stopId'];
    if (id) inspectStop({ id, name: station.dataset['stopName'], direction: station.dataset['dirId'] ?? null });
  }

  const stopCount = () => line().groups.reduce((sum, g) => sum + g.stops.length, 0);
  const empty = () => !line().both && !line().groups[0]!.stops.length;

  return (
    <div ref={box} class="stops-schematic-scroll" id="stops-schematic-scroll" style={{ display: props.shown ? 'block' : 'none' }} onClick={click}>
      <Show when={current()}>
        <Show when={!empty()} fallback={<div class="u-state-box">{t('timeline.noStops')}</div>}>
          <div class="schematic-container" style={{ '--schematic-line-color': line().color }}>
            <div class="schematic-header-summary">
              <div class="schematic-header-title-group">
                <span class="schematic-line-tag" style={{ background: line().color, color: contrastInk(line().color, line().view.data.textColor) }}>
                  {line().view.data.code || line().view.line || t('timeline.lineFallback')}
                </span>
                <span class="schematic-dir-title">
                  {line().both ? t('timeline.bothSummary', { dirs: line().groups.length, stops: stopCount() }) : line().groups[0]!.name}
                </span>
              </div>
              <span class="schematic-bus-active-count" data-dir-id="__header__" />
            </div>
            <Show when={line().both}>
              <div class="stops-directions-nav stops-directions-nav--spaced">
                <span class="stops-nav-label">{t('timeline.goTo')}</span>
                <div class="stops-nav-buttons">
                  <For each={line().groups} keyed={false}>
                    {(group, i) => (
                      <button type="button" class="btn-dir-jump" data-dir-target={`schematic-group-${group().dirId}`} title={t('timeline.jumpTitle', { name: group().name })}>
                        <span>{`${i === 0 ? '➔' : '⬅'} ${group().name}`}</span>
                        <span class="btn-dir-jump-badge">{t(group().stops.length === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: group().stops.length })}</span>
                      </button>
                    )}
                  </For>
                </div>
              </div>
            </Show>
            <For each={line().groups} keyed={false}>
              {(group, i) => (
                <Section
                  group={group()} index={i} both={line().both} query={props.query}
                  color={i === 0 ? line().color : line().secondary}
                />
              )}
            </For>
            <LooseClosedStops data={line().view.data} query={props.query} diagram />
          </div>
        </Show>
      </Show>
    </div>
  );
}

function Section(props: { group: StopGroup; index: number; both: boolean; color: string; query: string }) {
  return (
    <div class="schematic-dir-section" id={`schematic-group-${props.group.dirId}`}>
      <Show
        when={props.group.stops.length}
        fallback={
          <>
            <div class="stops-dir-header" style={{ 'border-left-color': props.color }}>
              <strong class="stops-dir-name">{props.group.name}</strong>
            </div>
            <div class="schematic-empty-dir">{t('timeline.noStopsDir')}</div>
          </>
        }
      >
        <div class="stops-dir-header" style={{ 'border-left-color': props.color }}>
          <div class="stops-dir-header-info">
            <div class="stops-dir-header-title-row">
              <span class="stops-dir-icon">{props.index === 0 ? '➔' : props.index === 1 ? '⬅' : '⇄'}</span>
              <strong class="stops-dir-name">{props.group.name}</strong>
              <span class="stops-dir-count-pill">{t(props.group.stops.length === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: props.group.stops.length })}</span>
              <Show when={props.both}><span class="schematic-bus-active-count" data-dir-id={props.group.dirId} /></Show>
            </div>
          </div>
          <Show when={props.both}>
            <button type="button" class="btn-select-dir-view" data-dir-id={props.group.dirId} title={t('timeline.filterDirTitle')}>
              <span>{t('timeline.filterDir')}</span>
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6" /></svg>
            </button>
          </Show>
        </div>
        <div class="schematic-spine-wrapper">
          <div class="schematic-spine-line" style={{ background: props.color }} />
          <For each={props.group.stops} keyed={false}>
            {(stop, i) => (
              <>
                <For each={closedBefore(lineView()?.data, props.group.dirId, stopId(stop()))} keyed={false}>
                  {(closed) => <ClosedStation stop={closed()} dirId={props.group.dirId} color={props.color} query={props.query} />}
                </For>
                <Station stop={stop()} index={i} last={i === props.group.stops.length - 1} dirId={props.group.dirId} color={props.color} query={props.query} />
              </>
            )}
          </For>
        </div>
      </Show>
    </div>
  );
}

function Station(props: { stop: LineStop; index: number; last: boolean; dirId: string; color: string; query: string }) {
  const id = createMemo(() => rowId(props.stop));
  const hub = createMemo(() => hubAt(props.stop));
  const place = held(hub);
  const target = createMemo(() => isTargetStop(props.stop, savedTargetStopId()));
  const match = createMemo(() => Boolean(props.query) && matchesInSchematic(props.stop, props.query));
  const hubLabelDiffers = () => hub() && place().label.trim().toLowerCase() !== String(props.stop.name || '').trim().toLowerCase();
  return (
    <div class={['schematic-stop-block', { 'schematic-match': match(), 'schematic-dimmed': Boolean(props.query) && !match() }]}>
      <div
        class={['schematic-station-item', { 'is-target': target(), 'is-hub': Boolean(hub()), 'is-terminus': props.index === 0 || props.last }]}
        data-stop-id={id()} data-stop-name={props.stop.name} data-dir-id={props.dirId}
      >
        <div class="schematic-node-col" aria-hidden="true">
          <div class={['schematic-node-circle', { 'hub-circle': Boolean(hub()), 'target-circle': target(), 'cancelled-circle': Boolean(props.stop.isCancelled) }]} style={{ 'border-color': props.color }}>
            <Show when={hub()} fallback={<span class="schematic-node-num">{props.index + 1}</span>}>
              <span class="schematic-node-hub-icon">{place().icon}</span>
            </Show>
          </div>
        </div>
        <div class="schematic-content-col">
          <button type="button" class="schematic-station-btn" data-stop-id={id()} data-stop-name={props.stop.name} data-dir-id={props.dirId}>
            <span class="schematic-stop-name-row">
              <span class={['schematic-stop-name', { 'is-cancelled': Boolean(props.stop.isCancelled) }]}>{props.stop.name}</span>
              <Show when={target()}><span class="schematic-target-badge">{`⭐ ${t('stop.selected')}`}</span></Show>
              <Show when={props.stop.isCancelled}>
                <span class="schematic-cancelled-badge">{t(props.stop['divertedBy'] ? 'timeline.divertedBadge' : 'timeline.cancelledBadge')}</span>
              </Show>
            </span>
            <Show when={hubLabelDiffers()}>
              <span class="schematic-hub-badge"><span>{place().icon}</span><span>{place().label}</span></span>
            </Show>
            <span class="schematic-stop-meta">
              <span class="nerd-only">{`#${props.stop.code || id()}`}</span>{' '}
              <Show when={props.stop.zone}><span>{props.stop.zone}</span></Show>
            </span>
          </button>
          <div class="schematic-docked-buses-container" data-dir-id={props.dirId} data-stop-idx={props.index} />
        </div>
      </div>
      <Show when={!props.last}>
        <div class="schematic-segment-row">
          <div class="schematic-segment-line" style={{ background: props.color }} />
          <div class="schematic-segment-buses" data-dir-id={props.dirId} data-stop-idx={props.index} />
        </div>
      </Show>
    </div>
  );
}
