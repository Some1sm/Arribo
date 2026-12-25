/** The step-by-step guide: a modal sheet over the map, one step at a time. */
import { untrack } from 'solid-js';
import type { JSX } from '@solidjs/web';
import { safeCssColor } from '../../shared/colors';
import { t } from '../../shared/i18n/runtime';
import { Dialog } from '../../shared/ui/Dialog';
import { fmtDepartureTime, fmtMeters } from './format';
import type { GuideStep } from './guide';
import { CompassBadgeIcon } from './icons';
import type { Planner } from './planner';
import type { Guide as GuideState } from './view';
import { rich } from './rich';
import { NO_CODE } from '../../shared/lineCode';

interface Words {
  title: string;
  desc: JSX.Element;
  details: JSX.Element;
}

function words(step: GuideStep, guide: GuideState): Words {
  const strong = (text: string | undefined) => <strong>{text}</strong>;
  switch (step.type) {
    case 'walk':
      return {
        title: t('plan.guideWalkFirstTitle'),
        desc: rich('plan.guideWalkFirstDesc', {
          from: strong(step.walk.fromName || guide.originName || t('plan.originFallback')),
          stop: strong(step.leg.fromStop.name),
        }),
        details: t(step.walk.approximate ? 'plan.guideWalkFirstDetailsApprox' : 'plan.guideWalkFirstDetails', {
          dist: fmtMeters(step.walk.distanceMeters),
          min: step.walk.walkingMinutes,
        }),
      };
    case 'board':
      return {
        title: step.leg.lineCode === NO_CODE ? t('plan.guideBoardBus') : t('plan.guideBoardTitle', { line: step.leg.lineCode }),
        desc: rich('plan.guideBoardDesc', {
          badge: <span class="planner-leg-badge planner-leg-badge-inline" style={{ background: safeCssColor(step.leg.lineColor) }}>{step.leg.lineCode}</span>,
          stop: strong(step.leg.fromStop.name),
          dest: strong(step.leg.destination || step.leg.toStop.name || ''),
        }),
        details: t('plan.guideDeparture', {
          time: fmtDepartureTime(step.leg.departureTime),
          source: t(step.leg.isRealTime ? 'plan.guideSourceRt' : 'plan.guideSourceOfficial'),
        }),
      };
    case 'stay':
      return {
        title: t('plan.stayTitle'),
        desc: rich('plan.stayOn', { stop: strong(step.leg.fromStop.name), dest: strong(step.leg.destination || step.leg.toStop.name) }),
        details: t('plan.guideDeparture', {
          time: fmtDepartureTime(step.leg.departureTime),
          source: t(step.leg.isRealTime ? 'plan.guideSourceRt' : 'plan.guideSourceOfficial'),
        }),
      };
    case 'ride': {
      const n = Number(step.leg.stopsCount || step.leg.stopCount || 0);
      const min = Math.round(step.leg.travelTimeMins || step.leg.durationMinutes || 0);
      return {
        title: t(n === 1 ? 'plan.guideRideTitleOne' : 'plan.guideRideTitleMany', { n }),
        desc: t(n === 1 ? 'plan.guideRideDescOne' : 'plan.guideRideDescMany', { n, min }),
        details: rich('plan.guideAlightPrep', { stop: strong(step.leg.toStop.name) }),
      };
    }
    case 'transfer':
      return {
        title: t('plan.guideTransferTitle'),
        desc: rich(step.walk.approximate ? 'plan.guideTransferDescApprox' : 'plan.guideTransferDesc', {
          dist: fmtMeters(step.walk.distanceMeters),
          min: step.walk.walkingMinutes,
          from: strong(step.leg.toStop.name),
          to: strong(step.next.fromStop.name),
        }),
        details: step.next.lineCode === NO_CODE ? t('plan.guideTransferBus') : t('plan.guideTransferDetails', { line: step.next.lineCode }),
      };
    case 'dest':
      return {
        title: t('plan.guideDestTitle'),
        desc: rich(step.walk.approximate ? 'plan.guideDestDescApprox' : 'plan.guideDestDesc', {
          dist: fmtMeters(step.walk.distanceMeters),
          min: step.walk.walkingMinutes,
          from: strong(step.walk.fromName),
          to: strong(step.walk.toName || guide.destName || t('plan.destFallback')),
        }),
        details: t('plan.guideDestDetails'),
      };
  }
}

export function Guide(props: { planner: Planner }) {
  const planner = untrack(() => props.planner);
  const guide = () => planner.guide();
  const total = () => guide().steps.length;
  const current = () => guide().steps[guide().index];
  const step = () => {
    const value = current();
    return value ? words(value, guide()) : null;
  };

  return (
    <Dialog class="nav-guide-backdrop" id="nav-guide-modal" aria-labelledby="nav-guide-title" open={guide().open} onClose={planner.closeGuide}
      initialFocus="#btn-close-nav-guide" fallbackFocus={() => document.querySelector<HTMLElement>('.btn-start-guided-nav')}>
      <div class="nav-guide-sheet">
        <div class="nav-guide-header">
          <div class="nav-guide-title-row">
            <span class="nav-guide-badge">
              <CompassBadgeIcon />{' '}
              <span id="nav-guide-title">{t('plan.guideTitle')}</span>
            </span>
            <span class="nav-guide-step-counter" id="nav-guide-step-counter">
              {t('plan.guideStepCounter', { cur: guide().index + 1, total: total() || 3 })}
            </span>
          </div>
          <button type="button" class="nav-guide-close-btn" id="btn-close-nav-guide" title={t('plan.guideCloseTitle')}
            aria-label={t('plan.guideCloseTitle')} onClick={planner.closeGuide}>&times;</button>
        </div>

        <div class="nav-guide-progress-bar">
          <div class="nav-guide-progress-fill nav-guide-progress-fill-init" id="nav-guide-progress-fill"
            style={total() ? { width: `${Math.round(((guide().index + 1) / total()) * 100)}%` } : undefined} />
        </div>

        <div class="nav-guide-body" id="nav-guide-body" aria-live="polite">
          {step() ? (
            <div class="nav-step-card">
              <div class="nav-step-icon-bubble">•</div>
              <div class="nav-step-content">
                <h2 class="nav-step-title">{step()?.title}</h2>
                <div class="nav-step-desc">{step()?.desc}</div>
                <div class="nav-step-details">{step()?.details}</div>
              </div>
            </div>
          ) : null}
        </div>

        <div class="nav-guide-footer">
          <button type="button" class="btn-nav-step" id="btn-nav-prev" disabled={guide().index === 0} onClick={() => planner.stepGuide(-1)}>
            <span>{t('plan.guidePrev')}</span>
          </button>
          <button type="button" class="btn-nav-step primary" id="btn-nav-next" onClick={() => planner.stepGuide(1)}>
            <span>{total() ? t(guide().index === total() - 1 ? 'plan.guideFinish' : 'plan.guideNext') : t('plan.guideNextStatic')}</span>
          </button>
        </div>
      </div>
    </Dialog>
  );
}
