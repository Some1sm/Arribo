/** The title and sentence of a search that gave no routes, on screen and read out. */
import { t } from '../../shared/i18n/runtime';
import type { View } from './planner';

export function failureText(view: View): { title: string; desc: string } {
  if (view.kind === 'not_found') return { title: t('plan.notFoundTitle'), desc: view.serverMessage || t('plan.notFoundFallback') };
  if (view.kind === 'no_routes') return { title: t('plan.noRoutesTitle'), desc: view.serverMessage || t('plan.noRoutesFallback') };
  if (view.kind !== 'network_error') return { title: '', desc: '' };
  if (view.errKind === 'offline') return { title: t('plan.offlineErrTitle'), desc: t('plan.offlineErrDesc') };
  if (view.errKind === 'unavailable') return { title: t('plan.serverUnavailableTitle'), desc: t('plan.serverUnavailableDesc') };
  const desc = view.errKind === 'http' && view.httpStatus
    ? t('plan.httpError', { status: view.httpStatus })
    : view.serverMessage || t('plan.connectErrDesc');
  return { title: t('plan.connectErrTitle'), desc };
}
