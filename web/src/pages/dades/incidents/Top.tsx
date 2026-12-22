/** The ranking tab: the biggest delays, and what the figures count. */
import { Show } from 'solid-js';
import type { IncidentsResponse } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { esc } from '../../../shared/text';
import type { LineColors } from '../common/colors';
import { num } from '../common/text';
import { IncidentTable } from './IncidentTable';
import type { Summary } from './model';
import type { InspectTarget } from './parts';

function DataQuality(props: { summary: Summary }) {
  const q = () => props.summary.dataQuality ?? {};
  const listed = () => {
    const n = props.summary.listedCommercialEpisodes;
    return n !== undefined ? esc(t('dades.dqListed', { n, limit: props.summary.commercialEpisodeLimit ?? '' })) : '';
  };
  const body = () =>
    t('dades.dqBody', {
      raw: num(props.summary.rawSamplesOverThreshold ?? props.summary.totalRecordedIncidents),
      worst: props.summary.worstBasis === 'visits' ? t('dades.dqWorstVisits') : '',
      listed: listed(),
    });
  return (
    <Show when={q().totalRawRows || q().rowsWithoutVehicleId}>
      <div class="inc-dq-banner">
        <div class="inc-dq-layout">
          <div>
            <div class="inc-dq-title">{t('dades.dqTitle')}</div>
            <div class="inc-dq-body" innerHTML={body()} />
            <div class="inc-dq-note">{q().episodesNote}</div>
            <Show when={(props.summary.nonRealtimeSampleCount ?? 0) > 0}>
              <div
                class="inc-dq-note"
                innerHTML={t('dades.dqNonRt', { n: num(props.summary.nonRealtimeSampleCount), pct: props.summary.nonRealtimeSamplePct ?? 0 })}
              />
            </Show>
          </div>
          <div class="inc-dq-meta">
            {t('dades.dqRawCount', { n: num(q().totalRawRows) })}
            <br />
            {t('dades.dqNoVeh', { n: num(q().rowsWithoutVehicleId) })}
            <br />
            {t('dades.dqNoProv', { n: num(q().rowsWithoutProvenance) })}
            <br />
            {t('dades.dqEpisodes', {
              n: num(q().distinctEpisodes),
              gap: q().episodeGapMinutes ? t('dades.dqGapMin', { m: q().episodeGapMinutes! }) : '',
            })}
          </div>
        </div>
      </div>
    </Show>
  );
}

export function TopSection(props: {
  data: IncidentsResponse;
  hours: number;
  colors: LineColors;
  onInspect: (target: InspectTarget) => void;
}) {
  const rows = () => props.data.topIncidents ?? [];
  const min = () => props.data.summary?.minDelayThreshold || 5;
  const moved = () => props.data.investigationIncidents?.length ?? 0;
  return (
    <>
      <div class="inc-top-bar">
        <div class="inc-top-note">
          <span>{t('dades.incTopNote', { min: min() })}</span>
        </div>
        <Show when={moved() > 0}>
          <div class="inc-top-moved">{t('dades.incTopMoved', { n: moved() })}</div>
        </Show>
      </div>
      <Show when={rows().length} fallback={<div class="inc-empty-box-lg">{t('dades.incTopEmpty', { min: min(), h: props.hours })}</div>}>
        <IncidentTable kind="top" rows={rows()} colors={props.colors} onInspect={props.onInspect} />
      </Show>
      <DataQuality summary={props.data.summary ?? {}} />
    </>
  );
}
