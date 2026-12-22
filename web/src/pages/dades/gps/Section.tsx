/** "Where buses lose GPS": filters, the sentence, the map with its list and the ranking of buses. */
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
import { summaryText } from './model';
import { Rich } from '../common/Rich';

export default function GpsSection(props: GpsProps) {
  const gaps = createGaps();
  const extras = createSpotExtras();
  const [choice, setChoice] = createSignal<Filters>(untrack(() => defaultFilters(props.locked)));
  const [minChoice, setMin] = createSignal(1);
  const [selected, setSelected] = createSignal<GapCell | null>(null);
  let mapElement!: HTMLDivElement;
  let map: GapsMap | null = null;
  const [mapReady, setMapReady] = createSignal(false);
  // Framed on a new answer and when the slider is let go, not while it is dragged.
  let fit = true;

  const data = () => gaps.loaded().data;
  const agency = () => data()?.agency || choice().agency;
  const mode = () => (data()?.signalMode as 'gps' | 'stop' | undefined) || choice().mode;
  const rail = () => isRailAgency(agency());
  const stopMode = () => data()?.signalMode === 'stop';
  const allCells = createMemo(() => data()?.cells ?? []);
  const max = () => allCells().reduce((m, c) => Math.max(m, c.count || 0), 1);
  const min = () => Math.min(Math.max(1, minChoice()), max());
  const cells = createMemo(() => (min() > 1 ? allCells().filter((c) => c.count >= min()) : allCells()));
  const mapped = () => Boolean(data()?.totals?.mapped);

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
  createEffect(data, () => {
    fit = true;
  });
  createEffect(
    () => ({ ready: mapReady(), data: data(), min: min() }),
    ({ ready, data: answer, min: least }) => {
      setSelected(null);
      if (!ready) return;
      map?.show(
        answer?.totals?.mapped ? { cells: answer.cells ?? [], gaps: answer.gaps ?? [], stopMode: answer.signalMode === 'stop' } : null,
        least,
        fit,
      );
      fit = false;
    },
  );
  createEffect(selected, (cell) => map?.select(cell));

  const onMin = (value: number, released: boolean) => {
    if (released) fit = true;
    setMin(value);
    // Letting go on the value already drawn still frames it.
    if (released) {
      flush();
      if (fit && data()?.totals?.mapped) {
        map?.show({ cells: allCells(), gaps: data()!.gaps ?? [], stopMode: stopMode() }, min(), true);
        fit = false;
      }
    }
  };

  const busChip = () => data()?.vehicleId || '';
  const empty = () => {
    const d = data();
    if (d === null) return t('dades.gpsNoDataShort');
    if (d && !d.totals?.mapped) return d.signalMode === 'stop' ? t('dades.gpsStopEmptyMap') : t('dades.gpsEmptyMap');
    return '';
  };

  function Summary() {
    const note = () => gaps.loaded().note;
    const kept = () => (data() ? t('dades.gpsKeptPrev') : '');
    return (
      <p class="gps-gaps-summary" id="gps-gaps-summary" aria-live="polite">
        <Show
          when={!note()}
          fallback={
            <>
              <Show when={note()?.kind === 'loading'}>{t('dades.gpsLoading')}</Show>
              <Show when={note()?.kind === 'rate'}>
                {t('dades.gpsRateLimited', { s: (note() as { seconds?: number } | null)?.seconds ?? 0, kept: kept() })}
              </Show>
              <Show when={note()?.kind === 'error'}>
                {t('dades.gpsLoadError', { kept: kept() })}{' '}
                <button type="button" class="observatori-pill-btn gps-bus-clear" data-gps-retry onClick={() => gaps.load(gapsUrl(choice(), daysOf(props.hours)))}>
                  {t('dades.gpsRetry')}
                </button>
              </Show>
            </>
          }
        >
          <Show when={data()}>
            {(d) => (
              <>
                <Show when={busChip()}>
                  <button
                    type="button"
                    class="observatori-pill-btn active gps-bus-clear"
                    data-gps-bus-clear
                    aria-label={t('dades.gpsShowAllBusesAria')}
                    onClick={() => pickBus('')}
                  >
                    {t('dades.gpsBusChip', { id: busChip() })}
                  </button>{' '}
                </Show>
                <span><Rich text={summaryText(d(), choice().agency, cells().length, min())} /></span>
              </>
            )}
          </Show>
        </Show>
      </p>
    );
  }

  return (
    <section class="gps-gaps-card" id="gps-gaps-section" role="tabpanel" aria-labelledby="tab-dades-signal">
      <div class="gps-gaps-head">
        <div class="data-health-header-left">
          <SignalOffIcon />
          <div>
            <h3 id="gps-gaps-title" class="gps-gaps-title">{rail() ? t('dades.gpsTitleRail') : t('dades.gpsTitle')}</h3>
            <p class="gps-gaps-subtitle" id="gps-gaps-subtitle">
              {stopMode() ? t('dades.gpsStopSubtitle') : rail() ? t('dades.gpsSubtitleRail') : t('dades.gpsSubtitle')}
            </p>
            <p class="gps-gaps-subtitle dades-all-only">{t('dades.gpsTrainsNote')}</p>
          </div>
        </div>
        <GapFilters
          choice={choice()}
          locked={props.locked}
          agencies={gaps.agencies()}
          dataLines={data()?.lines ?? []}
          mode={mode()}
          agency={agency()}
          min={min()}
          max={max()}
          set={set}
          onMin={onMin}
        />
      </div>
      <Summary />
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
            <span>
              <i class="gps-gaps-dot" />
              <span>{t('dades.gpsTagSingle')}</span>
            </span>
            <span>
              <i class="gps-gaps-line" />
              <span>{t('dades.gpsLegendSegment')}</span>
            </span>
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
    </section>
  );
}
