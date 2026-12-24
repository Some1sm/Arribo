/** Other lines that stop within a short walk of the inspected stop. */
import { createEffect, createMemo, createSignal, For, Show } from 'solid-js';
import { disclosureProps } from '../../../../shared/a11y/disclosure';
import { LatestRequest } from '../../../../shared/api/client';
import { contrastInk } from '../../../../shared/colors';
import { t } from '../../../../shared/i18n/runtime';
import { closeStop } from '../../state/dialogs';
import { openLine } from '../../state/route';
import { setPendingTarget } from './pendingTarget';

interface Connection {
  lineId?: string;
  code?: string;
  color?: string;
  textColor?: string;
  agency?: string;
  stopId?: string;
  stopName?: string;
  distanceMeters?: number;
}

const SHOWN = 12;
const COLLAPSED = 3;

export function HubConnections(props: { open: boolean; lat: number | null; lon: number | null; lineId: string | null }) {
  const request = new LatestRequest();
  const [found, setFound] = createSignal<readonly Connection[]>([]);
  const [expanded, setExpanded] = createSignal(false);

  /** As text: a refresh of the line around the dialog brings the same stop again. Null while closed. */
  const wanted = createMemo(() => {
    const { lat, lon, lineId } = props;
    if (!props.open) return null;
    if (lat === null || lon === null || (lat === 0 && lon === 0)) return '';
    return `/api/hub/connections?lat=${lat.toFixed(6)}&lon=${lon.toFixed(6)}&radius=180${lineId ? `&excludeLineId=${encodeURIComponent(lineId)}` : ''}`;
  });
  createEffect(wanted, (url) => {
    // The list stays while the dialog fades out.
    if (url === null) return undefined;
    setFound([]);
    setExpanded(false);
    if (!url) return undefined;
    request.json<{ connections?: Connection[] }>(url)
      .then((data) => setFound(Array.isArray(data?.connections) ? data.connections : []))
      .catch(() => { /* an extra: nothing to say without it */ });
    return () => request.cancel();
  });

  const visible = () => found().slice(0, SHOWN);
  const extra = () => visible().length - COLLAPSED;
  const open = (c: Connection) => {
    closeStop();
    if (!c.lineId) return;
    if (c.stopId) setPendingTarget(c.stopId);
    openLine(c.lineId);
  };

  return (
    <div id="modal-hub-connections" class={['modal-hub-connections', { 'is-expanded': expanded() }]} hidden={!found().length}>
      <Show when={found().length}>
        <div class="modal-hub-header">
          <div class="modal-hub-heading">⇄ {t('modal.hubConnections')} ({found().length})</div>
          <Show when={extra() > 0}>
            <button
              type="button"
              class="modal-hub-toggle"
              {...disclosureProps({ expanded: expanded(), expandLabel: t('modal.hubToggleExpand', { count: extra() }), collapseLabel: t('modal.hubToggleCollapse'), controlsId: 'modal-hub-pills' })}
              onClick={() => setExpanded((v) => !v)}
            >
              <span class="modal-hub-toggle-count" hidden={expanded()}>+{extra()}</span>
              <svg class="modal-hub-toggle-chevron" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
            </button>
          </Show>
        </div>
        <div id="modal-hub-pills" class="modal-hub-pills">
          <For each={visible()}>
            {(c, i) => (
              <button
                type="button"
                class={['modal-hub-pill', { 'modal-hub-pill--extra': i() >= COLLAPSED }]}
                title={`${c.agency || ''} — ${c.stopName || ''}${Number.isFinite(Number(c.distanceMeters)) ? ` · ${Math.round(Number(c.distanceMeters))} m` : ''}`}
                onClick={() => open(c)}
              >
                <span class="modal-hub-pill-code" style={{ background: c.color || '#0ea5e9', color: contrastInk(c.color || '#0ea5e9', c.textColor) }}>{c.code || c.lineId}</span>
                <span class="modal-hub-pill-meta">{c.agency || ''}</span>
              </button>
            )}
          </For>
        </div>
      </Show>
    </div>
  );
}
