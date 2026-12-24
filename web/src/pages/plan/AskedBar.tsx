/** Over the routes: what was asked for, and the trips before and after the ones shown. */
import { Show, untrack } from 'solid-js';
import { t } from '../../shared/i18n/runtime';
import { fmtMoment } from './format';
import type { Planner } from './planner';
import type { Asked } from './view';

const momentWords = ({ mode, at }: Asked) =>
  (mode === 'now' ? t('plan.askedNow') : Number.isFinite(at) ? t(mode === 'arrive' ? 'plan.askedArrive' : 'plan.askedLeave', { time: fmtMoment(at) }) : '');

/** What the trips do without, or nothing. */
export function WishNote(props: { planner: Planner; asked: Asked }) {
  const { wishes } = untrack(() => props.planner);
  const words = () => [
    props.asked.without.length ? t('plan.askedWithout', { names: props.asked.without.map(wishes.nameOf).join(', ') }) : '',
    props.asked.stepFree ? t('plan.askedStepFree') : '',
  ].filter(Boolean).join(' ');
  return (
    <Show when={words()}>
      <p class="service-note plan-asked-note" role="note">
        {words()}{' '}
        <button type="button" class="plan-link-button" id="plan-clear-wishes" onClick={() => props.planner.clearWishes()}>{t('plan.clearWishes')}</button>
      </p>
    </Show>
  );
}

export function AskedBar(props: { planner: Planner; asked: Asked; tooLate: boolean }) {
  const planner = untrack(() => props.planner);
  const button = (side: 'earlier' | 'later') => (
    <button type="button" class="btn btn-secondary btn-sm" id={`plan-${side}`} title={t(`plan.${side}Title`)} disabled={!planner.canMove(props.asked, props.tooLate, side)}
      onClick={() => void planner.move(side)}>
      {t(`plan.${side}`)}
    </button>
  );
  return (
    <>
      <div class="plan-asked">
        {button('earlier')}
        <p class="plan-asked-text">{momentWords(props.asked)}</p>
        {button('later')}
      </div>
      <Show when={props.tooLate}>
        <p class="service-note" role="note">{t('plan.tooLate')}</p>
      </Show>
    </>
  );
}
