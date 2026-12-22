/** "El Termòmetre": the last 24 hours as one card, to copy or download. */
import { createMemo, createSignal, onSettled, Show } from 'solid-js';
import type { Termometre, TermometreResponse } from '../../../shared/api/analytics';
import { isAbortError, LatestRequest } from '../../../shared/api/client';
import { copyTextWithFeedback } from '../../../shared/clipboard';
import { t } from '../../../shared/i18n/runtime';
import { figures, gradeColors, hasNoData } from './figures';
import { downloadSvg } from './svg';

const HOURS = 24;
const TTL_MS = 45000;
let cached: { at: number; data: Termometre } | null = null;

type State = { status: 'loading' } | { status: 'error'; kind: 'generate' | 'connect' } | { status: 'ready'; data: Termometre };

function Tile(props: { kind: string; label: string; value: string; sub: string; small?: boolean }) {
  return (
    <div class={`termometre-metric-tile termometre-metric-tile--${props.kind}`}>
      <span class="termometre-metric-label">{props.label}</span>
      <span class={['termometre-metric-val', `termometre-metric-val--${props.kind}`, { 'termometre-metric-val--sm': Boolean(props.small) }]}>{props.value}</span>
      <span class="termometre-metric-sub">{props.sub}</span>
    </div>
  );
}

function Badge(props: { grade: string | null; color?: string }) {
  return (
    <div
      class={['termometre-grade-badge', { 'termometre-grade-badge--empty': props.grade === null }]}
      style={props.color ? { 'border-color': props.color } : undefined}
    >
      <div>
        <div class="termometre-grade-label">{t('dades.termGradeLabel')}</div>
        <div class={['termometre-grade-letter', { 'termometre-grade-letter--empty': props.grade === null }]} style={props.color ? { color: props.color } : undefined}>
          {props.grade ?? '—'}
        </div>
      </div>
    </div>
  );
}

function Heading(props: { subtitle: string }) {
  return (
    <div>
      <span class="termometre-eyebrow">{t('dades.termEyebrow')}</span>
      <h3 class="termometre-title">{t('dades.termTitle')}</h3>
      <span class="termometre-subtitle">{props.subtitle}</span>
    </div>
  );
}

/** No grade, champion, bottleneck or peak hour, and nothing to export. */
function NoData(props: { hours: number }) {
  return (
    <div class="termometre-scorecard" id="termometre-card-root">
      <div class="termometre-header">
        <Heading subtitle={t('dades.termLastHours', { h: props.hours })} />
        <Badge grade={null} />
      </div>
      <div class="termometre-nodata-banner">
        <strong class="u-text-warning">{t('dades.termNoDataTitle')}</strong> {t('dades.termNoDataText')}
      </div>
      <div class="termometre-metrics-grid">
        <Tile kind="muted" label={t('dades.termChampLabel')} value="—" sub={t('dades.termNoSamples')} />
        <Tile kind="muted" small label={t('dades.termWorstLabel')} value="—" sub={t('dades.termNoSamples')} />
        <Tile kind="muted" label={t('dades.termPeakLabel')} value="—" sub={t('dades.termNoSamples')} />
        <Tile kind="muted" label={t('dades.kpiPunctuality')} value="—" sub={t('dades.termZeroVisits')} />
      </div>
    </div>
  );
}

function Scorecard(props: { data: Termometre }) {
  const f = createMemo(() => figures(props.data));
  const color = () => gradeColors(f().grade).css;
  const share = (e: MouseEvent) => {
    const button = e.currentTarget as HTMLElement;
    const v = f();
    const text = t('dades.termShareText', {
      h: v.hours,
      grade: v.grade,
      pct: v.punctuality,
      champ: v.champion,
      champPct: v.championPct,
      worst: v.worstStop,
      worstDelay: v.worstDelay,
      peak: v.peak,
      visits: v.visits,
    });
    void copyTextWithFeedback(text, button.querySelector('span'), { feedbackText: '✓', durationMs: 1800, promptLabel: t('dades.termSharePrompt') });
  };
  return (
    <div class="termometre-scorecard" id="termometre-card-root">
      <div class="termometre-header">
        <Heading subtitle={t('dades.termSubtitle')} />
        <Badge grade={f().grade} color={color()} />
      </div>
      <div class="termometre-metrics-grid">
        <Tile kind="live" label={t('dades.termChampLabel')} value={`${f().champion} (${f().championPct} ${t('dades.opOnTimeWord')})`} sub={t('dades.termAvgDelayLabel', { val: f().championDelay })} />
        <Tile kind="danger" label={t('dades.termWorstLabel')} value={f().worstStop} sub={`${f().worstLine} • ${t('dades.termAvgDelaySuffix', { val: f().worstDelay })}`} />
        <Tile kind="warning" label={t('dades.termPeakLabel')} value={f().peak} sub={t('dades.termPeakNetSuffix', { val: f().peakDelay })} />
        <Tile kind="scheduled" label={t('dades.kpiPunctuality')} value={f().punctuality} sub={t('dades.termVisitsLabel', { n: f().visits })} />
      </div>
      <div class="termometre-actions-row">
        <div class="termometre-window-note">{t('dades.termLastHours', { h: f().hours })}</div>
        <div class="termometre-actions-group">
          <button type="button" class="btn-secondary btn-termometre-action" id="btn-termometre-share" onClick={share}>
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <rect x="9" y="9" width="13" height="13" rx="2" ry="2" />
              <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
            </svg>
            <span>{t('dades.termShareBtn')}</span>
          </button>
          <button type="button" class="btn-secondary btn-termometre-action" id="btn-termometre-download" onClick={() => downloadSvg(f())}>
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
              <polyline points="7 10 12 15 17 10" />
              <line x1="12" y1="15" x2="12" y2="3" />
            </svg>
            <span>{t('dades.termDownloadBtn')}</span>
          </button>
        </div>
      </div>
    </div>
  );
}

export default function TermometrePanel() {
  const [state, setState] = createSignal<State>({ status: 'loading' });
  onSettled(() => {
    if (cached && Date.now() - cached.at < TTL_MS) {
      setState({ status: 'ready', data: cached.data });
      return undefined;
    }
    const request = new LatestRequest();
    request.json<TermometreResponse>(`/api/analytics/termometre?hours=${HOURS}`).then(
      (res) => {
        if (res?.success !== true || !res.termometre) return setState({ status: 'error', kind: 'generate' });
        cached = { at: Date.now(), data: res.termometre };
        setState({ status: 'ready', data: res.termometre });
      },
      (err) => {
        if (!isAbortError(err)) setState({ status: 'error', kind: 'connect' });
      },
    );
    return () => request.dispose();
  });
  const data = () => {
    const s = state();
    return s.status === 'ready' ? s.data : null;
  };
  const error = () => {
    const s = state();
    return s.status === 'error' ? t(s.kind === 'generate' ? 'dades.termGenError' : 'dades.termConnError') : null;
  };
  return (
    <>
      <Show when={state().status === 'loading'}>
        <div class="u-state-box-lg">
          <span class="loading-spinner-inline" /> {t('dades.termLoading')}
        </div>
      </Show>
      <Show when={error()}>
        <div class="u-state-box u-state-box-error">{error()}</div>
      </Show>
      <Show when={data()}>
        {(d) => (
          <Show when={!hasNoData(d())} fallback={<NoData hours={d().timeframeHours || 24} />}>
            <Scorecard data={d()} />
          </Show>
        )}
      </Show>
    </>
  );
}
