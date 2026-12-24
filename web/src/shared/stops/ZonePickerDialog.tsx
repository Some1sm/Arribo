/** "Choose a zone on the map": address search, city chips, GPS, radius and a live count. */
import { createEffect, createSignal, For, onCleanup, onSettled, Show, untrack } from 'solid-js';
import { announceStatus } from '../a11y/announce';
import { isAbortError, LatestRequest } from '../api/client';
import { geocodeUrl, nearbyStopsUrl, type GeocodeHit, type GeocodeResponse, type NearbyStopsResponse } from '../api/places';
import { attachCombobox, type Combobox } from '../combobox';
import { t, type Key } from '../i18n/runtime';
import { prefersReducedMotion } from '../settings';
import { Dialog } from '../ui/Dialog';
import { formatZoneRadius, type Zone } from './nearby';
import type { ZoneMap, ZoneMapFactory } from './zoneMap';

const CITIES: ReadonlyArray<[name: string, lat: number, lon: number]> = [
  ['Barcelona', 41.387, 2.17], ['Mataró', 41.5396, 2.4445], ['Badalona', 41.4501, 2.2474], ['Girona', 41.9794, 2.8214],
  ['Tarragona', 41.1189, 1.2445], ['Sabadell', 41.5463, 2.1086], ['Terrassa', 41.5632, 2.0089],
];
const RADII: ReadonlyArray<[number, string]> = [[300, '300 m'], [500, '500 m'], [800, '800 m'], [1500, '1,5 km'], [3000, '3 km'], [5000, '5 km']];

/** The server names no more stops than this. */
const MOST = 40;

type Preview =
  | { status: 'loading'; radius: number }
  | { status: 'empty'; radius: number }
  | { status: 'error'; radius: number }
  | { status: 'found'; radius: number; stops: number; lines: number };

export interface ZonePickerProps {
  open: boolean;
  /** The zone to start from (the one in use, or Mataró). */
  zone: Zone | null;
  createMap: ZoneMapFactory;
  onApply: (lat: number, lon: number, label: string, radius: number, labelKey: Key | null) => void;
  onClose: () => void;
}

function previewText(p: Preview): string {
  const r = formatZoneRadius(p.radius);
  if (p.status === 'loading') return t('zones.previewLoading');
  if (p.status === 'empty') return t('zones.previewEmpty', { r });
  if (p.status === 'error') return t('zones.previewError');
  return t('zones.previewFound', { stops: p.stops < MOST ? p.stops : `${MOST}+`, lines: p.stops < MOST ? p.lines : `${p.lines}+`, r });
}

export function ZonePickerDialog(props: ZonePickerProps) {
  const [radius, setRadiusSignal] = createSignal(800);
  const [activeCity, setActiveCity] = createSignal('');
  const [query, setQuery] = createSignal('');
  const [hits, setHits] = createSignal<readonly GeocodeHit[]>([]);
  const [note, setNote] = createSignal('');
  const [preview, setPreview] = createSignal<Preview>({ status: 'loading', radius: 800 });
  const geo = new LatestRequest();
  const nearby = new LatestRequest();
  // The dialog's working values. Plain fields: read at once, never rendered.
  const at = { lat: 41.5396, lon: 2.4445, radius: 800, label: '', labelKey: null as Key | null };
  let map: ZoneMap | null = null;
  let mapPending: Promise<void> | null = null;
  let input!: HTMLInputElement;
  let listbox!: HTMLDivElement;
  let mapElement!: HTMLDivElement;
  let combo: Combobox | null = null;
  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  let previewTimer: ReturnType<typeof setTimeout> | undefined;
  const fitTimers: ReturnType<typeof setTimeout>[] = [];

  const closeList = () => {
    combo?.close({ clearStatus: true });
    setHits([]);
    setNote('');
  };
  const stopAll = () => {
    clearTimeout(searchTimer);
    clearTimeout(previewTimer);
    fitTimers.splice(0).forEach(clearTimeout);
    geo.cancel();
    nearby.cancel();
    combo?.close({ clearStatus: true });
  };

  const say = (next: Preview) => {
    setPreview(next);
    announceStatus(previewText(next), 'polite');
  };

  const refreshPreview = async () => {
    say({ status: 'loading', radius: at.radius });
    try {
      const res = await nearby.json<NearbyStopsResponse>(
        nearbyStopsUrl(at.lat.toFixed(5), at.lon.toFixed(5), Math.round(at.radius), MOST, false));
      const stops = res?.stops ?? [];
      const lines = new Set(stops.flatMap((s) => (s.lines ?? []).map((l) => l.id || l.code || '')));
      map?.showStops(stops);
      say(stops.length
        ? { status: 'found', radius: at.radius, stops: stops.length, lines: lines.size }
        : { status: 'empty', radius: at.radius });
    } catch (err) {
      if (!isAbortError(err)) say({ status: 'error', radius: at.radius });
    }
  };
  const schedulePreview = () => {
    clearTimeout(previewTimer);
    previewTimer = setTimeout(refreshPreview, 180);
  };

  const setCenter = (lat: number, lon: number, label: string, pan = true, labelKey: Key | null = null) => {
    Object.assign(at, { lat, lon, label, labelKey });
    const zoom = at.radius >= 3000 ? 12 : at.radius >= 1500 ? 13 : 14;
    map?.setCenter(lat, lon, pan ? Math.max(map.zoom(), zoom) : null);
    schedulePreview();
  };

  const setRadius = (meters: number) => {
    at.radius = meters;
    setRadiusSignal(meters);
    map?.setRadius(meters);
  };

  const select = (hit: GeocodeHit | undefined) => {
    if (!hit || !Number.isFinite(hit.lat) || !Number.isFinite(hit.lon)) return;
    clearTimeout(searchTimer);
    setActiveCity('');
    setQuery(hit.name);
    closeList();
    setCenter(hit.lat, hit.lon, hit.name);
  };

  const search = async (value: string, pickFirst: boolean) => {
    const q = value.trim();
    if (q.length < 2) return closeList();
    const show = (message: string) => {
      setNote(message);
      setHits([]);
      queueMicrotask(() => combo?.open({ announce: true, emptyMessage: message }));
    };
    if (!pickFirst) show(t('zones.addressSearching'));
    try {
      const res = await geo.json<GeocodeResponse>(geocodeUrl(q));
      const found = res?.results ?? [];
      if (pickFirst && found.length) return select(found[0]);
      if (!found.length) return show(t('zones.addressEmpty'));
      setNote('');
      setHits(found);
      queueMicrotask(() => combo?.open({ announce: true }));
    } catch (err) {
      if (!isAbortError(err)) closeList();
    }
  };

  onSettled(() => {
    combo = attachCombobox({
      input,
      listbox,
      optionSelector: '.zone-address-item',
      openClass: 'open',
      selectFirstOnEnter: true,
      onSelect: (option) => select(untrack(hits)[Number(option.dataset.geoIdx)]),
    });
    return () => combo?.destroy();
  });
  onCleanup(() => {
    stopAll();
    geo.dispose();
    nearby.dispose();
    map?.destroy();
    map = null;
  });

  const recentre = () => {
    map?.invalidateSize();
    map?.fitCircle(28);
  };

  createEffect(
    () => props.open,
    (open) => {
      if (!open) return undefined;
      const zone = untrack(() => props.zone);
      Object.assign(at, {
        lat: zone?.lat ?? 41.5396,
        lon: zone?.lon ?? 2.4445,
        radius: zone?.radius ?? 800,
        label: zone?.label || 'Mataró',
        labelKey: null,
      });
      setRadiusSignal(at.radius);
      requestAnimationFrame(() => {
        const ready = () => {
          fitTimers.push(setTimeout(recentre, 60), setTimeout(recentre, 260));
          schedulePreview();
        };
        if (map) {
          map.setCenter(at.lat, at.lon, at.radius >= 3000 ? 12 : 13);
          map.setRadius(at.radius);
          ready();
          return;
        }
        mapPending ??= untrack(() => props.createMap)(mapElement, { lat: at.lat, lon: at.lon, radius: at.radius }).then((created) => {
          map = created;
          map.onPick((lat, lon) => {
            setActiveCity('');
            setCenter(lat, lon, t('zones.customArea'), false, 'zones.customArea');
          });
          ready();
        }, () => {
          mapPending = null;
        });
      });
      return stopAll;
    },
  );

  const gps = () => {
    if (!navigator.geolocation || window.isSecureContext === false) return;
    navigator.geolocation.getCurrentPosition(
      (pos) => setCenter(pos.coords.latitude, pos.coords.longitude, t('stopFeat.yourGps'), true, 'stopFeat.yourGps'),
      () => {},
      { timeout: 5000, maximumAge: 60000, enableHighAccuracy: false },
    );
  };
  const apply = () => {
    const { lat, lon, label, radius: r, labelKey } = at;
    closeList();
    props.onClose();
    props.onApply(lat, lon, label || t('zones.customArea'), r, labelKey);
  };

  return (
    <Dialog open={props.open} onClose={() => props.onClose()} id="zone-picker-modal-backdrop" aria-labelledby="zone-picker-modal-title"
      initialFocus={() => input}>
      <div class="modal-card zone-picker-modal">
        <button type="button" class="modal-close-btn" id="zone-picker-close-btn" aria-label={t('common.close')} onClick={() => props.onClose()}>×</button>
        <div class="line-picker-header zone-picker-header">
          <div class="target-badge zone-picker-badge">{t('zones.badge')}</div>
          <h3 class="line-picker-title" id="zone-picker-modal-title">{t('zones.title')}</h3>
          <p class="line-picker-subtitle">{t('zones.subtitle')}</p>
        </div>

        <div class="zone-address-search">
          <div class="zone-address-input-wrap">
            <svg class="zone-address-icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" aria-hidden="true"><circle cx="11" cy="11" r="8" /><line x1="21" y1="21" x2="16.65" y2="16.65" /></svg>
            <input ref={input} type="text" id="zone-address-input" class="zone-address-input" autocomplete="off"
              placeholder={t('zones.addressPlaceholder')} aria-label={t('zones.addressAria')} value={query()}
              onInput={(e) => {
                const value = e.currentTarget.value;
                setQuery(value);
                clearTimeout(searchTimer);
                if (value.trim().length < 2) closeList();
                else searchTimer = setTimeout(() => search(value.trim(), false), 320);
              }}
              onKeyDown={(e) => {
                if (e.key !== 'Enter' || e.defaultPrevented) return;
                e.preventDefault();
                clearTimeout(searchTimer);
                if (e.currentTarget.value.trim().length >= 2) search(e.currentTarget.value, true);
              }} />
            <button type="button" id="btn-zone-address-clear" class={['zone-address-clear', { 'u-hidden': !query().trim() }]}
              style={query().trim() ? { display: 'inline-flex' } : undefined} aria-label={t('line.clearSearch')}
              onClick={() => {
                setQuery('');
                closeList();
                input.focus();
              }}>✕</button>
          </div>
          <div ref={listbox} class="zone-address-dropdown" id="zone-address-dropdown" role="listbox" aria-label={t('util.combobox.suggestionsLabel')}>
            <Show when={note()}><div class="zone-address-empty">{note()}</div></Show>
            <For each={hits()} keyed={false}>
              {(hit, i) => (
                <button type="button" class="zone-address-item" role="option" data-geo-idx={String(i)}>
                  <span class="zone-address-item-icon" aria-hidden="true">{hit().type === 'stop' ? '🚏' : '📍'}</span>
                  <span class="zone-address-item-text">
                    <span class="zone-address-item-main">{hit().name}</span>
                    <Show when={hit().subtitle}><span class="zone-address-item-sub">{hit().subtitle}</span></Show>
                  </span>
                </button>
              )}
            </For>
          </div>
        </div>

        <div class="zone-city-chips" id="zone-city-chips">
          <For each={CITIES}>
            {([name, lat, lon]) => (
              <button type="button" class={['zone-city-chip', { active: activeCity() === name }]} data-lat={lat.toFixed(4)} data-lon={lon.toFixed(4)} data-name={name}
                onClick={() => {
                  setActiveCity(name);
                  setCenter(lat, lon, name);
                }}>{name}</button>
            )}
          </For>
          <button type="button" class="zone-city-chip zone-city-chip-gps" id="btn-zone-picker-gps" onClick={gps}>
            <span aria-hidden="true">📍</span>
            <span>{t('zones.gpsBtn')}</span>
          </button>
        </div>

        <div class="zone-map-wrap">
          <div ref={mapElement} id="zone-picker-map" class="zone-picker-map" />
        </div>

        <div class="zone-radius-bar">
          <div class="zone-radius-top">
            <label for="zone-radius-slider" class="zone-radius-label">
              <span>{t('zones.radiusLabel')}</span>: <strong id="zone-radius-value">{formatZoneRadius(radius())}</strong>
            </label>
            <div class="zone-radius-pills" id="zone-radius-pills">
              <For each={RADII}>
                {([meters, label]) => (
                  <button type="button" class={['zone-radius-pill', { active: radius() === meters }]} data-radius={String(meters)}
                    onClick={() => {
                      setRadius(meters);
                      if (!prefersReducedMotion()) requestAnimationFrame(() => map?.fitCircle(24));
                      else map?.fitCircle(24);
                      schedulePreview();
                    }}>{label}</button>
                )}
              </For>
            </div>
          </div>
          <input type="range" id="zone-radius-slider" class="zone-radius-slider" min="200" max="5000" step="100" value={radius()}
            aria-label={t('zones.radiusAria')}
            onInput={(e) => {
              setRadius(Number(e.currentTarget.value) || 800);
              schedulePreview();
            }} />
        </div>

        <div class="zone-picker-footer">
          <span class="zone-preview-pill" id="zone-preview-pill">{previewText(preview())}</span>
          <button type="button" class="btn-zone-apply" id="btn-zone-picker-apply" onClick={apply}>{t('zones.applyBtn')}</button>
        </div>
      </div>
    </Dialog>
  );
}
