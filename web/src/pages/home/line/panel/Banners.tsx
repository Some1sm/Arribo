/** The two warnings above the line: the bus feed is down, and notices of this line. */
import { createEffect, createMemo, createSignal, For, Show } from 'solid-js';
import { announceStatus } from '../../../../shared/a11y/announce';
import { isRailLineId } from '../../../../shared/colors';
import { lang, t } from '../../../../shared/i18n/runtime';
import { openNotices } from '../../state/dialogs';
import { upstreamOutage } from '../../state/fleet';
import { lineView } from '../../state/line';
import { withLineMap } from '../../state/lineMap';
import { activeLine } from '../../state/route';
import { decodeHtml, lineWarnings } from './disruptions';
import { noticeText } from '../../../../shared/text';

export function OutageBanner() {
  // The banner is about Mataró's bus feed; a rail line's data is its own.
  const shown = createMemo(() => upstreamOutage() && !isRailLineId(activeLine()));
  createEffect(shown, (on) => {
    if (on) announceStatus(`${t('line.outageTitle')}. ${t('line.outageDesc')}`, 'assertive');
  });
  return (
    <div id="upstream-outage-banner" class={['disruption-banner-card', { 'u-hidden': !shown() }]} style={{ display: shown() ? 'flex' : 'none' }}>
      <div class="disruption-banner-icon">ℹ️</div>
      <div class="disruption-banner-content">
        <strong id="upstream-outage-banner-title">{t('line.outageTitle')}</strong>
        <span id="upstream-outage-banner-desc">{t('line.outageDesc')}</span>
      </div>
    </div>
  );
}

interface RailAlert {
  header?: string;
  description?: string;
  lang?: string;
  url?: string;
  stops?: Array<{ name: string }>;
}

interface Alert {
  title: string;
  extra: string;
  stops: string;
  url: string;
}

function railAlert(a: RailAlert): Alert {
  const description = noticeText(a.description);
  const sentence = /^(.{20,140}?[.!?])(\s|$)/.exec(String(a.description || ''));
  const title = a.header || (sentence ? sentence[1]! : String(a.description || '').slice(0, 140)) || t('banner.defaultDesc');
  const header = String(a.header || '').trim();
  const repeated = header ? header.toLowerCase().includes(description.toLowerCase()) : title.toLowerCase() === description.toLowerCase();
  return {
    title: `${title}${a.lang && a.lang !== lang() ? ` [${a.lang.toUpperCase()}]` : ''}`,
    extra: description && !repeated ? description : '',
    stops: a.stops?.length ? t('railAlert.stations', { names: a.stops.map((s) => s.name).join(', ') }) : '',
    // The link comes from the operator's feed: web links only.
    url: /^https?:\/\//i.test(String(a.url || '')) ? a.url! : '',
  };
}

// Dismissed for this visit: the same notices do not come back.
const dismissed = new Set<string>();
const [dismissals, setDismissals] = createSignal(0);

export function NoticeBanner() {
  const notice = createMemo(() => {
    const view = lineView();
    const line = activeLine();
    if (!view || !line || view.line !== line) return null;
    const rail = isRailLineId(line);
    let title: string;
    let description: string;
    let signature: string;
    let alerts: Alert[] = [];
    if (rail) {
      const raw = Array.isArray(view.data.railAlerts) ? (view.data.railAlerts as RailAlert[]) : [];
      const first = raw[0];
      if (!first) return null;
      alerts = raw.map(railAlert);
      title = t('banner.alert', { title: alerts[0]!.title });
      description = [alerts[0]!.extra, alerts[0]!.stops].filter(Boolean).join(' · ');
      signature = `${line}|${raw.length}|${first.header || first.description || ''}`;
    } else {
      const id = String(view.data.lineId || view.data.id || line);
      const found = lineWarnings(view.data.disruptions, id);
      const first = found[0];
      if (!first) return null;
      title = t('banner.alert', { title: decodeHtml(first.title) });
      description = decodeHtml(first.description || first.affectedStops || t('banner.defaultDesc'));
      signature = `${id}|${found.length}|${first.title || ''}`;
    }
    dismissals();
    return dismissed.has(signature) ? null : { title, description, signature, alerts, rail };
  });
  const [open, setOpen] = createSignal(false);
  const expanded = () => Boolean(notice()?.rail) && open();

  let spoken = '';
  createEffect(() => {
    const n = notice();
    return n ? [n.title, n.description].filter(Boolean).join('. ') : '';
  }, (text) => {
    if (text && text !== spoken) announceStatus(text, 'assertive');
    spoken = text;
  });

  const dismiss = () => {
    const n = notice();
    if (!n) return;
    dismissed.add(n.signature);
    setDismissals((v) => v + 1);
    setOpen(false);
    withLineMap((map) => map.refreshSize());
  };

  return (
    <div
      id="route-disruption-banner"
      class={['disruption-banner-card', { 'u-hidden': !notice(), 'is-expanded': expanded() }]}
      style={{ display: notice() ? 'flex' : 'none' }}
    >
      <div class="disruption-banner-icon">⚠️</div>
      <div class="disruption-banner-content">
        <strong id="disruption-banner-title">{notice()?.title}</strong>
        <span id="disruption-banner-desc">{notice()?.description}</span>
        <Show when={notice()?.rail}>
          <div id="rail-alerts-drawer" class={['rail-alerts-drawer', { 'is-open': expanded() }]} aria-hidden={expanded() ? 'false' : 'true'}>
            <div class="rail-alerts-drawer-inner">
              <ul id="rail-alerts-list" class="rail-alerts-list">
                <For each={notice()?.alerts}>
                  {(a) => (
                    <li>
                      <strong>{a.title}</strong>
                      <Show when={a.extra}><p>{a.extra}</p></Show>
                      <Show when={a.stops}><p class="rail-alerts-stops">{a.stops}</p></Show>
                      <Show when={a.url}>
                        <a class="rail-alerts-link" href={a.url} target="_blank" rel="noopener noreferrer">{t('railAlert.more')}<span aria-hidden="true">↗</span></a>
                      </Show>
                    </li>
                  )}
                </For>
              </ul>
            </div>
          </div>
        </Show>
      </div>
      <div class="disruption-banner-actions">
        <button
          type="button"
          class="disruption-banner-btn"
          id="btn-view-disruption-details"
          aria-expanded={notice()?.rail ? (expanded() ? 'true' : 'false') : undefined}
          aria-controls={notice()?.rail ? 'rail-alerts-drawer' : undefined}
          onClick={() => {
            if (notice()?.rail) setOpen((v) => !v);
            else openNotices('');
          }}
        >
          <Show when={notice()?.rail} fallback={t('banner.details')}>
            <span>{(notice()?.alerts.length ?? 0) > 1 ? t('railAlert.showAll', { n: notice()!.alerts.length }) : t('banner.details')}</span>
            <svg class="disruption-banner-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
          </Show>
        </button>
        <button type="button" class="disruption-banner-close" id="btn-dismiss-disruption-banner" aria-label={t('banner.dismissAria')} title={t('banner.dismissAria')} onClick={dismiss}>&times;</button>
      </div>
    </div>
  );
}
