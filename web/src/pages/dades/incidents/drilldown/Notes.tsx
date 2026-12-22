/** The headline and the callouts above the samples: origin, short turn, skipped trip. */
import { Show } from 'solid-js';
import type { Episode } from '../../../../shared/api/gaps';
import { t } from '../../../../shared/i18n/runtime';
import { afterStop } from '../../common/text';
import { headlineOf, hhmm, originOf, originPlace, shortTurnOf, shortTurnWhy, signed } from './model';
import { Rich } from '../../common/Rich';

function Origin(props: { episode: Episode; onJump: () => void }) {
  return (
    <Show when={originOf(props.episode)}>
      {(origin) => (
        <div class="drilldown-callout drilldown-origin">
          <strong>{t('dades.invOriginTitle')}</strong>{' '}
          {origin().onTime
            ? t('dades.invOriginLastOnTime', {
                time: hhmm(origin().onTime?.time ?? 0),
                stop: origin().onTime?.stopName ?? '',
                delay: signed(origin().onTime?.delayMins ?? 0),
                before:
                  origin().tripsBefore > 0
                    ? origin().tripsBefore === 1
                      ? t('dades.invOriginPrevTrip')
                      : t('dades.invOriginTripsBefore', { n: origin().tripsBefore })
                    : '',
              })
            : t('dades.invOriginFirstAvail', { time: hhmm(origin().since.time), delay: signed(origin().since.delayMins) })}{' '}
          {origin().tripsBefore > 0 ? t('dades.invOriginCascade') : ''}{' '}
          {origin().events.length
            ? t('dades.invOriginGrew', { places: origin().events.map(originPlace).join('; ') })
            : t('dades.invOriginGradual')}{' '}
          <button type="button" class="btn-secondary btn-sm drilldown-jump" onClick={props.onJump}>
            {t('dades.invOriginJump')}
          </button>
        </div>
      )}
    </Show>
  );
}

function ShortTurn(props: { episode: Episode }) {
  return (
    <Show when={shortTurnOf(props.episode)}>
      {(turn) => {
        const joined = () => turn().trip.joinedMidRoute;
        const intro = () => {
          const towards = turn().trip.towards;
          return t('dades.stIntro', {
            towards: towards ? t('dades.invTripTowards', { dest: towards }) : '',
            stop: turn().firstStop,
          });
        };
        const skipped = () => {
          const j = joined();
          return t('dades.stSkipped', { n: j.skippedCount, span: j.firstSkipped ? ` (${j.firstSkipped} → ${j.lastSkipped})` : '' });
        };
        return (
          <div class="drilldown-callout">
            <strong>{t('dades.stTitle')}</strong> <span><Rich text={intro()} /></span> {skipped()} {shortTurnWhy(joined())}
          </div>
        );
      }}
    </Show>
  );
}

function Skipped(props: { episode: Episode }) {
  return (
    <Show when={props.episode.deadheadReturn}>
      {(dh) => {
        const body = () =>
          t('dades.invSkippedBody', {
            after: afterStop(dh().lastServedStop),
            lastTime: dh().lastServedTime,
            lastDelay: signed(dh().lastServedDelay),
            dep: dh().skippedDeparture ? t('dades.invSkippedDep', { time: dh().skippedDeparture! }) : '',
            from: dh().skippedFrom,
            to: dh().skippedTo,
            opp: dh().oppositeTripMinutes,
            ret: dh().returnMinutes,
            resumeStop: dh().resumeStop,
            resumeTime: dh().resumeTime,
            phantoms: dh().phantoms.map((p) => `${p.stopName} ${signed(p.delayMins)} min`).join(', '),
          });
        const gap = () => {
          const g = dh().unservedGap;
          if (!g) return '';
          return t('dades.invSkippedGap', {
            stop: g.stopName,
            from: g.fromTime,
            to: g.toTime,
            mins: g.minutes,
            headway: g.plannedHeadwayMinutes ? t('dades.invSkippedHeadway', { n: g.plannedHeadwayMinutes }) : '',
          });
        };
        return (
          <div class="drilldown-callout">
            <strong>{t('dades.invSkippedTitle')}</strong> {body()} {gap()}
          </div>
        );
      }}
    </Show>
  );
}

export function Notes(props: { episode: Episode; onJump: () => void }) {
  const headline = () => headlineOf(props.episode);
  return (
    <>
      <div class="drilldown-headline" style={{ '--tone': headline().tone }}>
        <div class="drilldown-headline-title">{headline().title}</div>
        <p class="drilldown-headline-text">{headline().text}</p>
      </div>
      <Origin episode={props.episode} onJump={props.onJump} />
      <ShortTurn episode={props.episode} />
      <Skipped episode={props.episode} />
    </>
  );
}
