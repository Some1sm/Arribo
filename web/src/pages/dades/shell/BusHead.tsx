/** The operator above the toolbar: its name, how its figures are obtained. */
import { t } from '../../../shared/i18n/runtime';
import { tierChipClass } from '../common/TierChip';
import { tk } from '../common/text';

export interface HeadInfo {
  name: string;
  tier: string;
  method: string;
}

export const BUS_HEAD: HeadInfo = { name: 'Mataró Bus', tier: 'measured', method: 'gps' };

export function BusHead(props: { head: HeadInfo }) {
  return (
    <header class="dades-bus-head" id="mataro-bus-tier-header" aria-labelledby="mataro-bus-title">
      <div class="op-head-title">
        <h2 id="mataro-bus-title" class="dades-bus-name">{props.head.name}</h2>
        <span class={['chip', 'chip-plain', tierChipClass(props.head.tier)]} data-tier={props.head.tier}>
          {props.head.tier === 'measured' ? t('tier.measured') : tk(`tier.${props.head.tier}`)}
        </span>
      </div>
      <p class="op-method" data-method={props.head.method}>{tk(`tier.method.${props.head.method}`)}</p>
    </header>
  );
}
