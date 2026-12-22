/** The evidence behind the delay: verdict, bus, where the times come from and the stored GPS. */
import { For, Show } from 'solid-js';
import type { Episode } from '../../../../shared/api/gaps';
import { t } from '../../../../shared/i18n/runtime';
import { verdictOf } from './model';

function Provenance(props: { value: string | undefined }) {
  const look = (): [string, string] => {
    switch (props.value) {
      case 'observed': return ['u-text-live', t('dades.provObserved')];
      case 'derived_timetable': return ['u-text-secondary', t('dades.provDerived')];
      case 'derived_timetable_backfill': return ['u-text-warning', t('dades.provBackfill')];
      case 'mixed': return ['u-text-secondary', t('dades.provMixed')];
      default: return ['u-text-muted', t('dades.provNone')];
    }
  };
  return <span class={look()[0]}>{look()[1]}</span>;
}

function Gps(props: { episode: Episode }) {
  const ev = () => props.episode.evidence ?? {};
  const kept = () => Number(ev().snapshotRetentionHours) || 2;
  const stale = () => {
    const end = props.episode.tripKey?.endTs;
    return Number.isFinite(Number(end)) && Date.now() - Number(end) > kept() * 3600000;
  };
  return (
    <Show
      when={(ev().snapshotTrailPoints ?? 0) >= 2}
      fallback={
        <Show when={stale()} fallback={<span class="u-text-warning">{t('dades.invGpsNone')}</span>}>
          <span>{t('dades.invGpsExpired')}</span>
          <span class="drilldown-fact-note">{t('dades.invGpsKept', { h: kept() })}</span>
        </Show>
      }
    >
      <span class="u-text-live">{t('dades.invGpsPoints', { n: ev().snapshotTrailPoints! })}</span>
    </Show>
  );
}

export function Facts(props: { episode: Episode }) {
  const ep = () => props.episode;
  const verdict = () => verdictOf(ep().verdict);
  return (
    <dl class="drilldown-facts">
      <div class="drilldown-fact">
        <dt>{t('dades.invDtVerdict')}</dt>
        <dd>
          <strong style={{ color: verdict()[0] }}>{verdict()[1]}</strong>
          <span class="drilldown-fact-note">{verdict()[2]}</span>
        </dd>
      </div>
      <div class="drilldown-fact">
        <dt>{t('dades.invDtBus')}</dt>
        <dd>
          <Show
            when={ep().distinctVehicles?.length}
            fallback={
              <Show
                when={ep().evidence?.vehicleIdGapExplained}
                fallback={<span class="u-text-danger">{t('dades.invBusNoId')}</span>}
              >
                <span class="drilldown-fact-note">{t('dades.invBusGapPre')}</span>
              </Show>
            }
          >
            <For each={ep().distinctVehicles ?? []}>
              {(vehicle) => (
                <>
                  <span class="drilldown-bus-chip">{vehicle}</span>{' '}
                </>
              )}
            </For>
          </Show>
        </dd>
      </div>
      <Show when={ep().vehicleAmbiguous}>
        <div class="drilldown-fact">
          <dt>{t('dades.invDtWarn')}</dt>
          <dd class="u-text-warning">{t('dades.invAmbiguous')}</dd>
        </div>
      </Show>
      <div class="drilldown-fact">
        <dt>{t('dades.invDtSchedTime')}</dt>
        <dd>
          <Provenance value={ep().timesProvenance || ep().evidence?.timesProvenance} />
        </dd>
      </div>
      <div class="drilldown-fact">
        <dt>{t('dades.invDtGps')}</dt>
        <dd>
          <Gps episode={ep()} />
        </dd>
      </div>
    </dl>
  );
}
