/**
 * The map of the whole network: routes, every vehicle, their cards and legend. The landing page
 * drives it through `NetworkMap` (types.ts). Nothing runs while nothing changes: routes and
 * vehicles repaint after a move or new data, the animation only while a town bus is gliding.
 */
import L from 'leaflet';
import { openLineFrom } from '../shared/a11y/mapPopup';
import type { LatLon } from '../shared/api/line';
import type { CatalogLine, Operator } from '../shared/api/lines';
import { isHexColor } from '../shared/colors';
import { LANG_EVENT } from '../shared/i18n/runtime';
import { prefersReducedMotion } from '../shared/settings';
import { createBaseMap, type MapTheme } from './base';
import { CroppedVehicleLayer } from './croppedVehicles';
import { NetworkFeeds, POSITIONS_TTL_MS, type NetworkLinePayload } from './networkFeeds';
import { canonicalLineCode, otherLineVisible, otherLinesOpen, parseLineFilter, townLineVisible, userFilter } from './networkFilter';
import { Fleet, type FleetDot, type Tokens } from './networkFleet';
import { decodePolyline, emptyBox, extend, normalizeCoords, unitX, unitY, type UnitBox } from './networkGeo';
import { besideCards, frameCatalonia, panPopupIntoView, readTokens } from './networkView';
import { buildLegend, routeHits, type TownRoute, type OtherRoute } from './networkRoutesView';
import { RouteLayer, routeStroke, type RouteStroke } from './networkRoutes';
import { vehiclePopupHtml } from './popup';
import { regionalPopupHtml, routePopupHtml, trainPopupHtml } from './popupNetwork';
import type { NetworkCounts, NetworkFilter, NetworkMap, NetworkMapHandlers, VehicleCard } from './types';
import { VehicleLayer } from './vehicleCanvas';

const CENTER: [number, number] = [41.72, 1.82];
const ZOOM = 8;
/** Farther out than this the bus routes are thin and faint: they are more than a thousand. */
const THIN_BUSES_BELOW = 11;

export interface NetworkMapOptions {
  theme: MapTheme;
  handlers: NetworkMapHandlers;
}

export class ArriboNetworkMap implements NetworkMap {
  readonly leaflet: L.Map;
  readonly fleet: Fleet;
  readonly routes: RouteLayer;
  readonly vehicles: VehicleLayer;
  readonly townVehicles: VehicleLayer;
  readonly townRoutes = new Map<string, TownRoute>();
  otherRoutes: OtherRoute[] = [];
  private base: ReturnType<typeof createBaseMap>;
  private feeds: NetworkFeeds;
  private handlers: NetworkMapHandlers;
  private lines: readonly CatalogLine[] = [];
  private lineIds: Set<string> | null = null;
  private operators = new Map<string, string>();
  private townAt = 0;
  private townLost = false;
  private regionalLost = false;
  /** The vehicle whose card the page is showing. */
  private open: FleetDot | null = null;
  private legendTimer: ReturnType<typeof setTimeout> | undefined;
  private legendKey = '';
  private countsKey = '';
  private animation = 0;
  private lastFrame = 0;
  private home: { center: L.LatLng; zoom: number } | null = null;
  private lastPointer = 0;
  private destroyed = false;

  constructor(element: HTMLElement, options: NetworkMapOptions) {
    this.handlers = options.handlers;
    this.base = createBaseMap(element, { theme: options.theme, center: CENTER, zoom: ZOOM, zoomControl: true });
    const map = (this.leaflet = this.base.map);
    if (document.body.classList.contains('is-landing-view')) frameCatalonia(map);
    const pane = map.createPane('busPane');
    pane.style.zIndex = '410';
    pane.style.pointerEvents = 'none';
    this.fleet = new Fleet(readTokens());

    // Registered before the layers, so that what a zoom shows is settled when they repaint.
    map.on('zoomend', () => this.applyVisibility());
    this.routes = new RouteLayer({ padding: 0.15 }).addTo(map);
    this.vehicles = new VehicleLayer({ padding: 0.15, pane: 'busPane' }).addTo(map);
    this.townVehicles = new CroppedVehicleLayer({ padding: 0.15, pane: 'busPane' }).addTo(map);

    this.feeds = new NetworkFeeds({
      bbox: () => this.bbox(),
      railRoutes: (lines) => this.setRailRoutes(lines),
      busRoutes: (lines) => this.setBusRoutes(lines),
      vehicles: (lines) => this.setVehicles(lines),
      vehiclesFailed: () => this.townFailed(),
      framed: () => {
        this.fit(false);
        this.feeds.settle();
      },
      trains: (feed) => { this.fleet.applyTrains(feed); this.fleetChanged(); },
      regional: (feed) => { this.regionalLost = feed === null; this.fleet.applyRegional(feed); this.fleetChanged(); },
    });

    map.on('moveend', () => {
      this.feeds.moved();
      this.scheduleLegend();
    });
    map.on('click', (e: L.LeafletMouseEvent) => this.click(e));
    map.on('mousemove', (e: L.LeafletMouseEvent) => this.hover(e));
    map.on('popupopen', (e: L.PopupEvent) => this.popupOpened(e.popup));
    map.on('zoomend', () => this.zoomedIn());
    document.addEventListener(LANG_EVENT, this.relabel);
  }

  // ---------------------------------------------------------------- data

  setCatalog(lines: readonly CatalogLine[], operators: readonly Operator[]): void {
    this.lines = lines.filter((l) => l.trackable !== false);
    this.lineIds = this.lines.length ? new Set(this.lines.map((l) => String(l.id ?? '')).filter(Boolean)) : null;
    this.operators = new Map(operators.filter((o) => o.id).map((o) => [String(o.id), o.shortName || o.name || String(o.id)]));
    this.fleet.meta.clear();
    for (const l of lines) {
      if (!l.agencyId) continue;
      const ref = l.lineRef || `${l.agencyId}:${l.id || l.code}`;
      const byCode = `${l.agencyId}:${l.code || l.id}`;
      const meta = {
        code: l.code || l.id || '',
        name: l.name || '',
        agency: l.agency || l.agencyId,
        color: isHexColor(l.color) ? l.color.trim() : '',
        lineRef: ref,
        openable: Boolean(l.openable),
        ended: Boolean(l.timetableEnded),
      };
      this.fleet.meta.set(ref, meta);
      if (!this.fleet.meta.has(byCode)) this.fleet.meta.set(byCode, meta);
    }
    this.fleet.setTokens(this.fleet.tokens);
    this.repaint();
  }

  private wanted(line: NetworkLinePayload): boolean {
    return !this.lineIds || this.lineIds.has(String(line.id));
  }

  private lineCatalogEntry(code: string): CatalogLine | undefined {
    return this.lines.find((l) => (canonicalLineCode(l.code || l.id) || String(l.code || l.id).toUpperCase()) === code);
  }

  private setBusRoutes(payloads: NetworkLinePayload[]): void {
    for (const payload of payloads) {
      if (!this.wanted(payload)) continue;
      const code = canonicalLineCode(String(payload.code || payload.id).toUpperCase());
      if (!code) continue;
      const known = this.lineCatalogEntry(code);
      const color = payload.color || known?.color || '#009485';
      const name = payload.name || known?.name || '';
      const primary: LatLon[] = payload.enc ? decodePolyline(payload.enc) : normalizeCoords(payload.coords || payload.polyline);
      const secondary: LatLon[] = payload.secondaryEnc
        ? decodePolyline(payload.secondaryEnc)
        : normalizeCoords(payload.secondaryCoords || payload.secondaryPolyline);
      this.fleet.townLines.set(code, { color, name, primary, secondary });
      const strokes: RouteStroke[] = [];
      if (primary.length > 1) strokes.push(routeStroke(primary, color, { bus: true }));
      if (secondary.length > 1) strokes.push(routeStroke(secondary, color, { width: 2.2, opacity: 0.55, dashed: true, bus: true }));
      this.townRoutes.set(code, { code, color, name, strokes });
      this.fleet.redrawLine(code, this.inView);
    }
    this.collectStrokes();
    this.applyVisibility();
  }

  private setRailRoutes(payloads: NetworkLinePayload[]): void {
    this.otherRoutes = [];
    for (const l of payloads) {
      const path: LatLon[] = l.enc ? decodePolyline(l.enc) : normalizeCoords(l.path);
      if (path.length < 2 || !l.agencyId || !l.code) continue;
      const color = isHexColor(l.color) ? l.color : '#007a5a';
      const mode = l.mode || (l.agencyId === 'renfe_rodalies' || l.agencyId === 'fgc' ? 'rail' : 'bus');
      this.otherRoutes.push({
        agencyId: l.agencyId,
        code: l.code,
        mode,
        lineRef: l.lineRef || `${l.agencyId}:${l.code}`,
        stroke: routeStroke(path, color, { dashed: Boolean(l.fromStops), bus: mode === 'bus' }),
      });
    }
    this.collectStrokes();
    this.applyVisibility();
  }

  /** In drawing order: the trains, metro and trams over the buses. */
  private collectStrokes(): void {
    const others = this.otherRoutes.map((route) => route.stroke);
    this.routes.strokes = [
      ...[...this.townRoutes.values()].flatMap((route) => route.strokes),
      ...others.filter((stroke) => stroke.bus),
      ...others.filter((stroke) => !stroke.bus),
    ];
  }

  private pausedAt = 0;

  private townSeen(): void {
    this.townAt = Date.now();
    this.townLost = false;
  }

  private townFailed(): void {
    if (Date.now() - this.townAt < POSITIONS_TTL_MS) return;
    this.townLost = true;
    for (const code of [...this.fleet.townBuses.keys()]) this.fleet.applyLineBuses(code, [], this.inView);
    this.fleetChanged();
  }

  private setVehicles(payloads: NetworkLinePayload[]): void {
    this.townSeen();
    for (const payload of payloads) {
      if (!this.wanted(payload)) continue;
      this.fleet.applyLineBuses(String(payload.code || payload.id).toUpperCase(), payload.activeBuses, this.inView);
    }
    this.fleetChanged();
  }

  applySnapshot(vehicles: Parameters<NetworkMap['applySnapshot']>[0]): void {
    if (!vehicles.length) return;
    this.townSeen();
    this.fleet.applySnapshot(vehicles, this.inView);
    // The stream reports the town's buses only: the other canvas has nothing new to show.
    this.fleetChanged(false);
  }

  // ---------------------------------------------------------------- filters

  setLineFilter(filter: string): void {
    this.fleet.filter = parseLineFilter(filter);
    this.filtersChanged();
  }

  setUserFilter(filter: NetworkFilter): void {
    this.fleet.user = userFilter(filter);
    this.filtersChanged();
  }

  private filtersChanged(): void {
    this.fleet.applyFilters();
    this.applyVisibility();
    this.fleetChanged();
  }

  /** Which routes show, from the filters, and how strong the buses' are, from the zoom. */
  private applyVisibility(): void {
    const { filter, user } = this.fleet;
    for (const route of this.townRoutes.values()) {
      const visible = townLineVisible(route.code, filter, user);
      for (const stroke of route.strokes) stroke.visible = visible;
    }
    const open = otherLinesOpen(filter);
    for (const route of this.otherRoutes) {
      route.stroke.visible = open
        && otherLineVisible(filter, user, route.agencyId, route.code, route.mode, route.lineRef);
    }
    // The few lines of one operator, or picked one by one, stay strong.
    const many = (filter.kind === 'all' || filter.kind === 'mode') && user.onlyLines.size === 0;
    this.routes.thinBuses = many && this.leaflet.getZoom() < THIN_BUSES_BELOW;
    this.routes.requestDraw();
    this.scheduleLegend();
  }

  // ---------------------------------------------------------------- painting

  /** The visible dots, repainted; the open card follows; counter and legend are brought up. */
  private fleetChanged(others = true): void {
    this.repaint(others);
    this.reportCounts();
    this.animate();
  }

  private repaint(others = true): void {
    if (others) {
      const vehicles: FleetDot[] = [];
      for (const dot of this.fleet.trains.values()) if (dot.visible) vehicles.push(dot);
      for (const dot of this.fleet.regional.values()) if (dot.visible) vehicles.push(dot);
      this.vehicles.dots = vehicles;
      this.vehicles.requestDraw();
    }
    const town: FleetDot[] = [];
    for (const dot of this.fleet.town.values()) if (dot.visible) town.push(dot);
    this.townVehicles.dots = town;
    this.townVehicles.requestDraw();
    this.refreshCard();
    this.scheduleLegend();
  }

  private reportCounts(): void {
    const counts: NetworkCounts = this.fleet.counts();
    if (this.townLost || this.regionalLost) counts.busesUnknown = true;
    const key = Object.values(counts).join('|');
    if (key === this.countsKey) return;
    this.countsKey = key;
    this.handlers.onCounts(counts);
  }

  /** Once after the map has settled, however many things asked for it. */
  private scheduleLegend(): void {
    if (this.legendTimer !== undefined) return;
    this.legendTimer = setTimeout(() => {
      this.legendTimer = undefined;
      const items = buildLegend(this, this.viewBox(0), this.operators);
      const key = items.map((i) => `${i.color}|${i.text}`).join(',');
      if (key === this.legendKey) return;
      this.legendKey = key;
      this.handlers.onLegend(items);
    }, 120);
  }

  setTheme(theme: MapTheme): void {
    this.base.setTheme(theme);
    const tokens: Tokens = readTokens();
    this.fleet.setTokens(tokens);
    this.vehicles.requestDraw();
    this.townVehicles.requestDraw();
    this.scheduleLegend();
  }

  private animate(): void {
    if (this.animation || !this.feeds.running || !this.fleet.isMoving) return;
    this.lastFrame = 0;
    const frame = (now: number) => {
      this.animation = 0;
      const dt = this.lastFrame ? Math.min(0.06, Math.max(0.004, (now - this.lastFrame) / 1000)) : 0.0167;
      this.lastFrame = now;
      this.fleet.step(dt, prefersReducedMotion());
      this.townVehicles.draw();
      if (this.fleet.isMoving) this.animation = requestAnimationFrame(frame);
    };
    this.animation = requestAnimationFrame(frame);
  }

  // ---------------------------------------------------------------- view

  private viewBox(pad: number): UnitBox {
    const bounds = this.leaflet.getBounds().pad(pad);
    return { minX: unitX(bounds.getWest()), minY: unitY(bounds.getNorth()), maxX: unitX(bounds.getEast()), maxY: unitY(bounds.getSouth()) };
  }

  private inView = (x: number, y: number): boolean => {
    const box = this.viewBox(0.15);
    return x >= box.minX && x <= box.maxX && y >= box.minY && y <= box.maxY;
  };

  private bbox(): string {
    const b = this.leaflet.getBounds().pad(0.3);
    return [b.getSouth(), b.getWest(), b.getNorth(), b.getEast()].map((v) => v.toFixed(4)).join(',');
  }

  fit(animate?: boolean): void {
    const map = this.leaflet;
    const options: L.FitBoundsOptions = { padding: [30, 30], maxZoom: 15, ...besideCards() };
    if (animate !== undefined) options.animate = animate;
    if (this.fleet.filter.kind === 'all') {
      map.fitBounds([[40.52, 0.16], [42.86, 3.33]], options);
      return;
    }
    const box = emptyBox();
    for (const stroke of this.routes.strokes) if (stroke.visible) extend(box, stroke.box);
    if (box.minX > box.maxX) return;
    const corner = (x: number, y: number) => map.unproject([x * 256, y * 256], 0);
    map.fitBounds(L.latLngBounds(corner(box.minX, box.maxY), corner(box.maxX, box.minY)), options);
  }

  zoomAt(event: MouseEvent, direction: 1 | -1): void {
    const map = this.leaflet;
    this.home ??= { center: map.getCenter(), zoom: map.getZoom() };
    const zoom = map.getZoom() + direction;
    if (zoom > map.getMaxZoom() || zoom < map.getMinZoom()) return;
    map.setZoomAround(map.mouseEventToContainerPoint(event), zoom);
  }

  private zoomedIn(): void {
    if (this.home) this.handlers.onZoomedIn(this.leaflet.getZoom() > this.home.zoom + 0.01);
  }

  resetView(): void {
    if (!this.home) return;
    this.leaflet.setView(this.home.center, this.home.zoom, { animate: true });
    this.handlers.onZoomedIn(false);
  }

  setWheelZoom(on: boolean): void {
    this.base.setWheelZoom(on);
  }

  refreshSize(): void {
    this.leaflet.invalidateSize();
  }

  // ---------------------------------------------------------------- cards, popups and clicks

  private dotAt(latlng: L.LatLng): FleetDot | null {
    const x = unitX(latlng.lng);
    const y = unitY(latlng.lat);
    const zoom = this.leaflet.getZoom();
    // The town's buses are drawn on top.
    return (this.townVehicles.hit(x, y, zoom) ?? this.vehicles.hit(x, y, zoom)) as FleetDot | null;
  }

  private card(dot: FleetDot): VehicleCard {
    return {
      html: (notices) => {
        if (dot.source === 'train') return trainPopupHtml(dot.data, dot.operator, dot.lineRef);
        if (dot.source === 'regional') return regionalPopupHtml(dot.data, this.fleet.regionalAttribution);
        return vehiclePopupHtml(dot.data, { ...dot.context, ...notices });
      },
    };
  }

  /** The page shows it as a dialog: in a popup on the map the search card could cover it. */
  openCard(dot: FleetDot): void {
    this.leaflet.closePopup();
    this.open = dot;
    this.handlers.onVehicle(this.card(dot));
  }

  releaseVehicle(): void {
    this.open = null;
  }

  private refreshCard(): void {
    const dot = this.open;
    if (!dot) return;
    const current = (dot.source === 'train' ? this.fleet.trains : dot.source === 'regional' ? this.fleet.regional : this.fleet.town).get(dot.id);
    if (current === dot) {
      this.handlers.onVehicle(this.card(dot));
      return;
    }
    this.open = null;
    this.handlers.onVehicle({ ...this.card(dot), gone: true });
  }

  private popupOpened(popup: L.Popup): void {
    panPopupIntoView(this.leaflet, popup);
    popup.getElement()?.addEventListener('click', (event) => openLineFrom(event, this.handlers));
  }

  private click(event: L.LeafletMouseEvent): void {
    const dot = this.dotAt(event.latlng);
    if (dot) {
      this.openCard(dot);
      return;
    }
    const hits = routeHits(this, event.latlng, this.leaflet.getZoom(), this.routes.thinBuses);
    if (!hits.length) return;
    L.popup({ maxWidth: 300, className: 'netmap-route-leaflet-popup' })
      .setLatLng(event.latlng)
      .setContent(routePopupHtml(hits))
      .openOn(this.leaflet);
  }

  private hover(event: L.LeafletMouseEvent): void {
    const now = performance.now();
    if (now - this.lastPointer < 60) return;
    this.lastPointer = now;
    this.leaflet.getContainer().style.cursor = this.dotAt(event.latlng) ? 'pointer' : '';
  }

  private relabel = (): void => {
    this.refreshCard();
    this.legendKey = '';
    this.scheduleLegend();
  };

  // ---------------------------------------------------------------- life

  resume(): void {
    if (this.destroyed || this.feeds.running) return;
    // Back after a while: what was seen before says nothing of now.
    if (this.pausedAt && Date.now() - this.pausedAt > POSITIONS_TTL_MS) {
      for (const code of [...this.fleet.townBuses.keys()]) this.fleet.applyLineBuses(code, [], this.inView);
      this.fleet.applyTrains(null);
      this.fleet.applyRegional(null);
      this.fleetChanged();
    }
    this.feeds.start();
    this.animate();
  }

  pause(): void {
    if (this.feeds.running) this.pausedAt = Date.now();
    this.feeds.stop();
    cancelAnimationFrame(this.animation);
    this.animation = 0;
  }

  destroy(): void {
    if (this.destroyed) return;
    this.destroyed = true;
    this.pause();
    clearTimeout(this.legendTimer);
    document.removeEventListener(LANG_EVENT, this.relabel);
    this.base.destroy();
  }
}

export function createNetworkMap(element: HTMLElement, options: NetworkMapOptions): ArriboNetworkMap {
  return new ArriboNetworkMap(element, options);
}
