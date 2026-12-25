/** One route: duration, the walk and ride legs, notices, CO₂, fare and the guide button. */
import { For, Show } from 'solid-js';
import type { Itinerary, PlanConnection, PlanLeg, PlanWalk, StepFree } from '../../shared/api/plan';
import type { DayNote, StopNotice } from '../../shared/api/service';
import { changeWalk } from '../../shared/changeWalk';
import { safeCssColor } from '../../shared/colors';
import { t } from '../../shared/i18n/runtime';
import { DayNoteText } from '../../shared/ui/ServiceNote';
import { StopNotices } from '../../shared/ui/StopNotices';
import { Around, Change } from './Change';
import { fmtCo2, fmtDay, fmtDepartureTime, fmtDuration, fmtEuro, fmtKm, fmtMeters } from './format';
import { rich } from './rich';
import { leavesAt } from './when';

interface Props {
  it: Itinerary;
  index: number;
  selected: boolean;
  originName: string;
  destName: string;
  onSelect: (index: number) => void;
  onGuide: (index: number) => void;
  onShare: (index: number) => void;
}

/** Renfe's long-distance trains book a seat and publish no price (its regional ones, MD*, do neither). */
const needsBooking = (legs: PlanLeg[] | undefined) => (legs ?? []).some((leg) => leg.agencyId === 'renfe_ld' && !String(leg.lineCode).startsWith('MD'));

/** What to check of its rides that day, each thing once. */
function dayNotesOf(legs: PlanLeg[] | undefined): DayNote[] {
  const notes = new Map<string, DayNote>();
  for (const leg of legs ?? []) {
    if (leg.holiday) notes.set(leg.holiday + (leg.notice?.url ?? ''), leg.notice ?? { kind: leg.holiday });
  }
  return [...notes.values()];
}

/** A stop code is no place name. */
const placeName = (name: string | undefined) => (name && !/^\d+$/.test(name.trim()) ? name : '');

function WalkRow(props: { walk: PlanWalk; end?: boolean; name: string }) {
  return (
    <div class={['planner-walk-row', props.end ? 'planner-walk-row--end' : 'planner-walk-row--start']}>
      <span class="planner-walk-badge">{t('plan.walkBadge')}</span>
      <div>
        <span>{rich(props.end ? 'plan.walkTo' : 'plan.walkFrom', { name: <strong>{props.name}</strong> })}</span>{' '}
        <span class="planner-walk-meta">
          {t(props.walk.approximate ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: props.walk.walkingMinutes, dist: fmtMeters(props.walk.distanceMeters) })}
        </span>
      </div>
    </div>
  );
}

/** What is known of a ride for who cannot take stairs, in one line. */
function stepWords(leg: PlanLeg, { from, to, vehicle }: NonNullable<PlanLeg['stepFree']>): string {
  const all = [from, to, vehicle];
  if (all.every((say) => say === 'unknown')) return t('plan.stepsUnknown');
  if (all.every((say) => say === 'yes')) return t('plan.stepsNone');
  const say = (value: StepFree) => t(`plan.steps.${value}`);
  return t('plan.stepsOf', { from: leg.fromStop.name, a: say(from), to: leg.toStop.name, b: say(to), c: say(vehicle) });
}

function Leg(props: { leg: PlanLeg; before: PlanLeg | undefined; next: PlanLeg | undefined; change: PlanConnection | undefined; transfer: PlanWalk | null | undefined }) {
  const destination = () => props.leg.destination || props.leg.toStop?.name || '';
  const stops = () => Number(props.leg.stopsCount || props.leg.stopCount || 0);
  const minutes = () => Math.round(props.leg.travelTimeMins || props.leg.durationMinutes || 0);
  return (
    <>
      <Show when={props.leg.staysOn}>
        <div class="planner-change">
          <p class="planner-change-time">{rich('plan.stayOn', { stop: <strong>{props.leg.fromStop.name}</strong>, dest: <strong>{destination()}</strong> })}</p>
        </div>
      </Show>
      <Show when={props.before && !props.leg.staysOn ? props.change : undefined}>
        {(change) => <Change change={change()} leg={props.leg} before={props.before!} />}
      </Show>
      <Show when={!props.change && props.transfer && props.transfer.distanceMeters > 15 ? props.transfer : null}>
        {(walk) => (
          <div class="planner-transfer-walk">
            <span class="planner-walk-badge">{t('plan.transferBadge')}</span>
            <span>
              {rich(walk().approximate ? 'plan.transferWalkToApprox' : 'plan.transferWalkTo', {
                stop: <strong>{props.leg.fromStop.name}</strong>,
                min: walk().walkingMinutes,
                dist: fmtMeters(walk().distanceMeters),
              })}
            </span>
          </div>
        )}
      </Show>
      <div class="planner-leg-item">
        <div>
          <div class="planner-leg-header">
            <div class="planner-leg-title-group">
              <span class="planner-leg-badge" style={{ background: safeCssColor(props.leg.lineColor) }}>{props.leg.lineCode}</span>
              <Show when={props.leg.replacementBus}><span class="replacement-bus">{t('bus.insteadOfTrain')}</span></Show>
              <span class="planner-leg-dest">{destination() ? t('plan.towards', { dest: destination() }) : ''}</span>
            </div>
            <Show when={props.leg.canceled}><span class="planner-status-badge is-canceled">{t('plan.rideCanceled')}</span></Show>
            <Show when={!props.leg.canceled && props.leg.departureTime && props.leg.departureTime !== 'En breu'}>
              <span class={['planner-status-badge', props.leg.isRealTime ? 'is-live' : 'is-scheduled']}>
                {props.leg.departureTime}{t(props.leg.isRealTime ? 'plan.legLive' : 'plan.legTimetable')}
              </span>
            </Show>
          </div>
          <Show when={!props.leg.staysOn}>
            <div class="planner-leg-stop planner-leg-stop--board">{rich('plan.boardAt', { stop: <strong>{props.leg.fromStop.name}</strong> })}</div>
          </Show>
          <div class="planner-leg-stop">
            <Show when={!props.next?.staysOn} fallback={t(stops() === 1 ? 'plan.rideOne' : 'plan.rideMany', { n: stops(), min: minutes() })}>
              {rich(stops() === 1 ? 'plan.alightAtOne' : 'plan.alightAtMany', { stop: <strong>{props.leg.toStop.name}</strong>, n: stops(), min: minutes() })}
            </Show>
          </div>
          <Show when={props.leg.stepFree}>{(say) => <div class="planner-leg-stop planner-leg-steps">{stepWords(props.leg, say())}</div>}</Show>
        </div>
      </div>
    </>
  );
}

function Fare(props: { it: Itinerary }) {
  return (
    <Show when={props.it.fare?.cheapestSingle ? props.it.fare : null}>
      {(fare) => {
        const price = () => [
          t('plan.fareSingle', { price: fmtEuro(fare().cheapestSingle!.price) }),
          fare().perTripWithTen ? t('plan.farePerTrip', { price: fmtEuro(fare().perTripWithTen!.price) }) : '',
        ].filter(Boolean).join(' · ');
        const zones = () => fare().zones?.count;
        const since = () => String(fare().validFrom || '').split('-').reverse().join('/');
        return (
          <div class="planner-fare">
            <strong>{price()}</strong>
            <Show when={zones()}> <span>{t('plan.fareZones', { n: zones() ?? 0 })}</span></Show>
            <span class="planner-fare-note">
              {t('plan.fareNote', { date: since() })}{fare().needsRevalidation ? ` ${t('plan.fareRevalidate')}` : ''}
            </span>
          </div>
        );
      }}
    </Show>
  );
}

export function ItineraryCard(props: Props) {
  const it = () => props.it;
  const direct = () => it().type === 'direct';
  const transfers = () => Math.max(1, (it().legs?.length || 2) - 1);
  const wait = () => [it().legs[0]?.nextDepartureMins, it().nextDepartureMinutes, it().nextDepartureMins].find((n) => Number.isFinite(n)) ?? null;
  const live = () => Boolean(it().legs[0]?.isRealTime ?? it().isRealTime);
  /** The day asked for: a trip of another one says which. */
  const asked = () => it().requestedArrivalAt ?? it().requestedDepartureAt ?? undefined;
  const scheduled = () => {
    const { departureTime: departure, boardAt } = it().legs[0] ?? {};
    if (departure) return boardAt && departure !== 'En breu' ? fmtDay(boardAt, asked()) : fmtDepartureTime(departure);
    const minutes = wait();
    return minutes === null ? t('plan.theoretical') : `${minutes} min`;
  };
  const approximate = () => Boolean(it().walkToFirstStop?.approximate || it().legs.some((_, i) => i > 0 && changeWalk(it(), i - 1)?.approximate) || it().walkFromLastStop?.approximate);
  const startName = () => placeName(it().walkToFirstStop?.fromName) || props.originName || t('plan.originFallback');
  const endName = () => placeName(it().walkFromLastStop?.toName) || props.destName || t('plan.destFallback');
  const stopNotices = () => (it().notices ?? []).filter((n) => n.kind) as StopNotice[];
  const cityNotices = () => (it().notices ?? []).filter((n) => !n.kind);
  const longWalk = (walk: PlanWalk | null | undefined) => (walk && walk.distanceMeters > 15 ? walk : null);

  return (
    <div class={['planner-itinerary-card', { 'plan-itinerary-active': props.selected }]} data-itinerary-index={props.index}
      onClick={(e) => {
        if (!(e.target as Element).closest('a, .planner-card-footer button')) props.onSelect(props.index);
      }}>
      <button type="button" class="planner-itinerary-select-btn" data-itinerary-index={props.index} aria-pressed={props.selected ? 'true' : 'false'}>
        <span class="planner-card-header">
          <span class="planner-total-duration planner-total-duration--wrap">
            <span>~{fmtDuration(it().totalDurationMins)}</span>
            <Show when={live()} fallback={<span class="planner-status-badge planner-wait-badge is-scheduled">{t('plan.officialSched', { val: scheduled() })}</span>}>
              <span class="planner-status-badge planner-wait-badge is-live">
                <span class="planner-live-dot" />
                {wait() === null ? t('plan.rtLabel') : t('plan.rtInMins', { n: wait()! })}
              </span>
            </Show>
          </span>
          <span class={direct() ? 'planner-tag-direct' : 'planner-tag-transfer'}>
            {direct() ? t('plan.directRoute') : transfers() === 1 ? t('plan.oneTransfer') : t('plan.nTransfers', { n: transfers() })}
          </span>
        </span>
      </button>

      <Show when={it().requestedArrivalAt && it().legs[0]?.boardAt}>
        <p class="journey-timeline"><strong>{t('plan.leaveBy', { time: fmtDay(Math.floor(leavesAt(it()) / 60000) * 60000 - 60000, asked()) })}</strong></p>
      </Show>
      <p class="journey-timeline">
        {t('plan.timelineSummary', { time: it().arrivalAt ? fmtDay(it().arrivalAt!, asked()) : '--:--', walk: it().walkingMinutes || 0, wait: it().waitMinutes || 0, ride: Math.ceil(it().rideMinutes || 0) })}
      </p>
      <p class="planner-timing-note">
        {approximate() ? t('plan.approxWalkPrefix') : ''}{t(it().timingSource === 'heuristic' ? 'plan.timingHeuristic' : 'plan.timingAvailable')}
      </p>
      <Around next={it().nextOne} last={it().lastOne} isLast={!!it().isLast} />
      <For each={dayNotesOf(it().legs)} keyed={false}>
        {(note) => <div class="service-note"><DayNoteText note={note()} /></div>}
      </For>
      <div class="planner-legs-flow">
        <Show when={longWalk(it().walkToFirstStop)}>{(walk) => <WalkRow walk={walk()} name={startName()} />}</Show>
        <For each={it().legs}>
          {(leg, i) => <Leg leg={leg} before={it().legs[i() - 1]} next={it().legs[i() + 1]} change={it().connections?.[i() - 1]} transfer={i() > 0 ? changeWalk(it(), i() - 1) : null} />}
        </For>
        <Show when={longWalk(it().walkFromLastStop)}>{(walk) => <WalkRow end walk={walk()} name={endName()} />}</Show>
      </div>

      <Show when={needsBooking(it().legs)}>
        <p class="planner-timing-note">{t('plan.booking')}</p>
      </Show>
      <Show when={it().legs?.some((leg) => leg.unconfirmed)}>
        <p class="planner-timing-note">{t('plan.unconfirmed')}</p>
      </Show>
      <StopNotices list={stopNotices()} named />
      <Show when={cityNotices().length}>
        <div class="planner-itinerary-notices">
          <For each={cityNotices()}>
            {(notice) => (
              <div class="disruption-banner-card planner-service-notice">
                <span class="disruption-banner-icon planner-service-notice-icon">⚠️</span>
                <div class="disruption-banner-content planner-service-notice-content">
                  <strong class="planner-service-notice-title">{t('plan.serviceNotice')}</strong>
                  <span class="planner-service-notice-text">
                    <a href={linkOf(notice.url)} target="_blank" rel="noopener noreferrer" class="planner-service-notice-link">{notice.title}</a>
                  </span>
                </div>
              </div>
            )}
          </For>
        </div>
      </Show>

      <Show when={fmtCo2(it()) || it().transitDistanceKm}>
        <div class="planner-eco-strip">
          <Show when={fmtCo2(it())}>
            {(amount) => <span>{rich('plan.co2Savings', { amount: <strong>{amount()}</strong> })}</span>}
          </Show>
          <Show when={it().transitDistanceKm}>
            {(km) => <span class="planner-eco-distance">{t('plan.busDistance', { km: fmtKm(km()) })}</span>}
          </Show>
        </div>
      </Show>

      <Fare it={it()} />

      <div class="planner-card-footer">
        <button type="button" class="btn-start-guided-nav" data-itinerary-index={props.index} title={t('plan.startTripTitle')}
          onClick={() => props.onGuide(props.index)}>
          <span>{t('plan.startTrip')}</span>
        </button>
        <button type="button" class="btn btn-secondary btn-sm plan-share" title={t('plan.shareTitle')} onClick={() => props.onShare(props.index)}>
          {t('plan.share')}
        </button>
        <span class="planner-itinerary-status-hint">{props.selected ? t('plan.showingOnMap') : t('plan.clickToView')}</span>
      </div>
    </div>
  );
}

/** Only http(s) or a same-site path: an upstream notice link can never be a `javascript:` URL. */
function linkOf(url: string | undefined): string {
  const value = String(url || 'https://mataro.avanzagrupo.com/ca/avisos').trim();
  return /^https?:\/\//i.test(value) || (value.startsWith('/') && !value.startsWith('//')) ? value : '#';
}
