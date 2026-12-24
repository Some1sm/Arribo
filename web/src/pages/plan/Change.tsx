/** Between two rides: the walk, the time there is, and what to do when it may not be enough. */
import { Show } from 'solid-js';
import type { PlanConnection, PlanLeg, PlanTime } from '../../shared/api/plan';
import { t } from '../../shared/i18n/runtime';
import { fmtClock, fmtDay, fmtMeters } from './format';
import { rich } from './rich';

export function Change(props: { change: PlanConnection; leg: PlanLeg; before: PlanLeg }) {
  const change = () => props.change;
  const walk = () => (change().walk && change().walk!.distanceMeters > 15 ? change().walk! : null);
  const words = () => {
    if (change().missed) return t('plan.changeMissed', { line: props.leg.lineCode, time: fmtClock(props.leg.boardAt) });
    if (change().atRisk) return t('plan.changeRisk', { min: change().minutes, line: props.before.lineCode, late: change().lateMinutes ?? 0 });
    return t('plan.changeTime', { min: change().minutes });
  };
  /** The way on for who misses it: null is that there is none, undefined that nobody looked. */
  const otherwise = () => {
    const next = change().next;
    if (next === undefined) return '';
    return next ? t('plan.changeNext', { line: next.lineCode, time: fmtDay(next.departAt), arrive: fmtClock(next.arrivalAt) }) : t('plan.changeNoNext');
  };
  return (
    <div class={['planner-change', { 'is-risk': change().atRisk && !change().missed, 'is-missed': !!change().missed }]}>
      <Show when={walk()}>
        {(on) => (
          <div class="planner-transfer-walk">
            <span class="planner-walk-badge">{t('plan.transferBadge')}</span>
            <span>
              {rich(on().approximate ? 'plan.transferWalkToApprox' : 'plan.transferWalkTo', {
                stop: <strong>{props.leg.fromStop.name}</strong>,
                min: on().walkingMinutes,
                dist: fmtMeters(on().distanceMeters),
              })}
            </span>
          </div>
        )}
      </Show>
      <p class="planner-change-time">{words()}</p>
      <Show when={(change().atRisk || change().missed) && otherwise()}><p class="planner-change-next">{otherwise()}</p></Show>
    </div>
  );
}

/** When the next one by the same lines leaves, and the last of the day. */
export function Around(props: { next: PlanTime | null | undefined; last: PlanTime | null | undefined; isLast: boolean }) {
  const words = () => [
    props.next ? t('plan.nextOne', { time: fmtDay(props.next.departAt), arrive: fmtClock(props.next.arrivalAt) }) : '',
    props.isLast || !props.last || props.last.departAt === props.next?.departAt ? '' : t('plan.lastOne', { time: fmtClock(props.last.departAt) }),
  ].filter(Boolean).join(' ');
  return (
    <Show when={props.isLast || words()}>
      <p class="planner-around">
        <Show when={props.isLast}><strong>{t('plan.isLast')}</strong>{words() ? ' ' : ''}</Show>
        {words()}
      </p>
    </Show>
  );
}
