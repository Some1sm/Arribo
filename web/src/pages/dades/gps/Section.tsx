/** "Where buses lose GPS": two lists to choose from, three figures, the map with its list and the ranking of buses. */
import { createEffect, createMemo, createSignal, flush, onSettled, Show, untrack } from 'solid-js';
import type { GapCell } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { serviceArea } from '../../../shared/serviceArea';
import { currentTheme, theme } from '../../../shared/settings';
import { createGapsMap, type GapsMap } from '../../../map/gapsMap';
import { SignalOffIcon } from '../shell/icons';
import { GapBuses } from './Buses';
import { createGaps, daysOf, defaultFilters, gapsUrl, isRailAgency, type Filters } from './controller';
import type { GpsProps } from './Deferred';
import { GapDetail } from './Detail';
import { createSpotExtras } from './extras';
import { GapFilters } from './Filters';
import { GapList } from './List';
import { GapFigures } from './Figures';
import { HowCounted } from './HowCounted';
import { emptyText, singlesByDefault } from './model';

export default function GpsSection(props: GpsProps) {
  const gaps = createGaps();
  const extras = createSpotExtras();
  const [choice, setChoice] = createSignal<Filters>(untrack(() => defaultFilters(props.locked)));
  /** The reader's word on one-off losses; null leaves it to `singlesByDefault`. */
  const [singlesChoice, setSingles] = createSignal<boolean | null>(null);
  const [selected, setSelected] = createSignal<GapCell | null>(null);
  let mapElement!: HTMLDivElement;
  let map: GapsMap | null = null;
  const [mapReady, setMapReady] = createSignal(false);

  const data = () => gaps.loaded().data;
  const agency = () => data()?.agency || choice().agency;
  const mode = () => (data()?.signalMode as 'gps' | 'stop' | undefined) || choice().mode;
  const rail = () => isRailAgency(agency());
  const stopMode = () => data()?.signalMode === 'stop';
  const allCells = createMemo(() => data()?.cells ?? []);
  const singles = () => allCells().filter((c) => !c.recurrent).length;
  const showSingles = () => singlesChoice() ?? (data() ? singlesByDefault(data()!) : true);
  const cells = createMemo(() => (showSingles() ? allCells() : allCells().filter((c) => c.recurrent)));
  const mapped = () => Boolean(data()?.totals?.mapped);
  const faulty = () => data()?.buses?.some((b) => b.verdict === 'suspect') || Boolean(choice().hide);

  const set = (patch: Partial<Filters>) => {
    const next = { ...choice(), ...patch };
    if (patch.agency && patch.agency !== choice().agency) {
      Object.assign(next, { line: 'all', vehicle: '', hide: '' });
      if (patch.agency !== 'moventis') next.mode = 'gps';
    }
    setChoice(next);
  };

  // The scope of the page locks the operator; the period drops a picked bus.
  createEffect(
    () => props.locked,
    (locked) => {
      const target = defaultFilters(locked).agency;
      if (untrack(choice).agency === target) return;
      gaps.forget();
      setChoice(defaultFilters(locked));
    },
    { defer: true },
  );
  createEffect(
    () => daysOf(props.hours),
    () => {
      if (untrack(choice).vehicle) set({ vehicle: '' });
    },
    { defer: true },
  );
  createEffect(
    () => gapsUrl(choice(), daysOf(props.hours)),
    (url) => gaps.load(url),
  );

  const pickBus = (vehicle: string) => {
    set({ vehicle: vehicle && vehicle !== choice().vehicle ? vehicle : '' });
    flush();
    if (choice().vehicle) mapElement.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  };
  const pickCell = (cell: GapCell) => {
    mapElement.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    map?.focus(cell);
    setSelected(cell);
  };

  onSettled(() => {
    const area = serviceArea();
    map = createGapsMap(mapElement, {
      theme: currentTheme(),
      center: area?.center ?? [41.5405, 2.4445],
      zoom: area?.zoom ?? 14,
      onSelect: setSelected,
    });
    setMapReady(true);
    return () => {
      map?.destroy();
      map = null;
      gaps.dispose();
      extras.dispose();
    };
  });

  createEffect(theme, (next) => map?.setTheme(next));
  createEffect(
    () => ({ ready: mapReady(), data: data(), cells: cells() }),
    ({ ready, data: answer, cells: shown }) => {
      setSelected(null);
      if (!ready) return;
      map?.show(answer?.totals?.mapped ? { cells: shown, gaps: answer.gaps ?? [], all: answer.cells ?? [], stopMode: answer.signalMode === 'stop' } : null);
    },
  );
  createEffect(selected, (cell) => map?.select(cell));

  const busChip = () => data()?.vehicleId || '';
  const empty = () => {
    const d = data();
    if (d === null) return t('dades.gpsNoDataShort');
    if (d && !d.totals?.mapped) return d.signalMode === 'stop' ? t('dades.gpsStopEmptyMap') : t('dades.gpsEmptyMap');
    return '';
  };

  /** What is going on with the answer; empty when the figures speak for themselves. */
  function Status() {
    const note = () => gaps.loaded().note;
    const kept = () => (data() ? t('dades.gpsKeptPrev') : '');
    const text = () => {
      const n = note();
      if (n?.kind === 'loading') return data() ? '' : t('dades.gpsLoading');
      if (n?.kind === 'rate') return t('dades.gpsRateLimited', { s: n.seconds, kept: kept() });
      if (n?.kind === 'error') return t('dades.gpsLoadError', { kept: kept() });
      const d = data();
      return d && !d.totals?.mapped ? emptyText(d) : '';
    };
    return (
      <p class="gps-gaps-summary" id="gps-gaps-summary" aria-live="polite" hidden={!text()}>
        {text()}
        <Show when={note()?.kind === 'error'}>
          {' '}
          <button type="button" class="observatori-pill-btn gps-bus-clear" data-gps-retry onClick={() => gaps.load(gapsUrl(choice(), daysOf(props.hours)))}>
            {t('dades.gpsRetry')}
          </button>
        </Show>
      </p>
    );
  }

  return (
    <section class="gps-gaps-card" id="gps-gaps-section" role="tabpanel" aria-labelledby="tab-dades-signal" aria-busy={gaps.loaded().note?.kind === 'loading' ? 'true' : 'false'}>
      <div class="gps-gaps-head">
        <div class="data-health-header-left">
          <SignalOffIcon />
          <div>
            <h3 id="gps-gaps-title" class="gps-gaps-title">{rail() ? t('dades.gpsTitleRail') : t('dades.gpsTitle')}</h3>
            <p class="gps-gaps-subtitle" id="gps-gaps-subtitle">
              {stopMode() ? t('dades.gpsStopSubtitle') : rail() ? t('dades.gpsSubtitleRail') : t('dades.gpsSubtitle')}
            </p>
          </div>
        </div>
        <GapFilters
          choice={choice()}
          locked={props.locked}
          agencies={gaps.agencies()}
          dataLines={data()?.lines ?? []}
          mode={mode()}
          agency={agency()}
          set={set}
        />
      </div>
      <Status />
      <Show when={mapped() && data()}>
        {(d) => (
          <>
            <Show when={busChip()}>
              <button
                type="button"
                class="observatori-pill-btn active gps-picked-bus"
                data-gps-bus-clear
                aria-label={t('dades.gpsShowAllBusesAria')}
                onClick={() => pickBus('')}
              >
                {t('dades.gpsBusChip', { id: busChip() })}
              </button>
            </Show>
            <GapFigures data={d()} agency={choice().agency} />
          </>
        )}
      </Show>
      <div class="gps-gaps-layout">
        <div class="gps-gaps-map-wrap">
          <div class="gps-gaps-map-box">
            <div class="gps-gaps-map" id="gps-gaps-map" role="region" aria-label={t('dades.gpsMapAria')} ref={mapElement} />
            <div class="gps-gaps-empty" id="gps-gaps-empty" hidden={!empty()}>{empty()}</div>
          </div>
          <div class="gps-gaps-legend">
            <span>
              <i class="gps-gaps-dot recurrent" />
              <span id="gps-gaps-legend-recurrent">{rail() ? t('dades.gpsLegendRecurrentRail') : t('dades.gpsLegendRecurrent')}</span>
            </span>
            <Show when={singles() && singles() < allCells().length && !busChip()}>
              <label>
                <input type="checkbox" id="gps-gaps-singles" checked={showSingles()} onChange={(e) => setSingles(e.currentTarget.checked)} />
                <i class="gps-gaps-dot" />
                <span>{t('dades.gpsShowSingles', { n: singles() })}</span>
              </label>
            </Show>
            <Show when={agency() === 'mataro' && !busChip() && faulty()}>
              <label>
                <input type="checkbox" id="gps-gaps-hide" checked={Boolean(choice().hide)} onChange={(e) => set({ hide: e.currentTarget.checked ? 'suspect' : '', vehicle: '' })} />
                <span>{t('dades.gpsHideFaulty')}</span>
              </label>
            </Show>
          </div>
        </div>
        <div class="gps-gaps-side">
          <div class="gps-gaps-detail" id="gps-gaps-detail" aria-live="polite" hidden={!selected()}>
            <Show when={selected()}>
              {(cell) => (
                <GapDetail
                  cell={cell()}
                  days={daysOf(props.hours)}
                  agency={agency()}
                  stopMode={stopMode()}
                  rail={rail()}
                  extras={extras}
                  onClose={() => setSelected(null)}
                  onPaths={(spot, paths) => {
                    if (selected() === spot) map?.drawPaths(spot, paths);
                  }}
                  onHighlight={(id) => map?.highlight(id)}
                />
              )}
            </Show>
          </div>
          <GapList cells={mapped() ? cells() : []} selected={selected()} agency={agency()} stopMode={stopMode()} rail={rail()} onPick={pickCell} />
        </div>
      </div>
      <Show when={data()}>
        {(d) => <GapBuses data={d()} agency={agency()} rail={rail()} picked={choice().vehicle} onPick={pickBus} />}
      </Show>
      <HowCounted data={data()} stopMode={stopMode()} rail={rail()} />
    </section>
  );
}
