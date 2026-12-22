/** The operators panel, grouped by how their figures are obtained. */
import { For, Show } from 'solid-js';
import type { Operator } from '../../../shared/api/analytics';
import { locale, t } from '../../../shared/i18n/runtime';
import { TierChip } from '../common/TierChip';
import { tk } from '../common/text';
import { isActive, type OperatorsController } from './controller';
import { OperatorCard } from './Card';

export function groupByTier(ops: readonly Operator[]) {
  const predicted = ops.filter((o) => o.tier === 'predicted');
  const timetable = ops.filter((o) => o.tier === 'timetable');
  const measured = ops.filter((o) => o.tier !== 'predicted' && o.tier !== 'timetable');
  return {
    grouped: predicted.length > 0 || (timetable.length > 0 && measured.length > 0),
    groups: [
      { tier: 'measured', ops: measured, heading: 'tier.groupMeasured', note: '' },
      { tier: 'predicted', ops: predicted, heading: 'tier.groupPredicted', note: 'tier.predictedNote' },
      { tier: 'timetable', ops: timetable, heading: 'tier.groupTimetable', note: '' },
    ].filter((g) => g.ops.length),
  };
}

export function OperatorsSection(props: { controller: OperatorsController; scope: () => string; onJump: (id: string) => void }) {
  const c = () => props.controller;
  const hidden = () => (c().known() ? !isActive(c().ops()) : !c().failed());
  const shown = () => {
    const s = props.scope();
    return s === 'all' || s === 'mataro' ? c().ops() : c().ops().filter((o) => o.id === s);
  };
  const layout = () => groupByTier(shown());
  // Rows keyed by id: a poll rebuilds only the cards whose figures changed.
  const Card = (p: { op: () => Operator }) => <OperatorCard controller={c()} operator={p.op()} onJump={props.onJump} />;
  const updated = () => {
    const at = c().generatedAt();
    return at ? new Date(at).toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' }) : '';
  };
  return (
    <section id="operators-section" class="card" aria-labelledby="operators-title" hidden={hidden()}>
      <div class="card-header">
        <div>
          <h3 id="operators-title" class="card-title">{t('ops.sectionTitle')}</h3>
          <p class="card-subtitle">{t('ops.sectionSubtitle')}</p>
        </div>
        <div class="op-section-tools">
          <span id="operators-updated" class="op-updated" aria-live="polite">{updated()}</span>
        </div>
      </div>
      <div id="operators-body" class={['op-grid', { 'op-grid-grouped': layout().grouped }]}>
        <Show when={!c().failed()} fallback={<p class="op-empty">{t('ops.loadError')}</p>}>
          <Show when={layout().grouped} fallback={<For each={shown()} keyed={(o) => o.id}>{(op) => <Card op={op} />}</For>}>
            <For each={layout().groups} keyed={(g) => g.tier}>
              {(group) => (
                <section class="op-tier-group" data-tier-group={group().tier} aria-labelledby={`op-tier-heading-${group().tier}`}>
                  <header class="op-tier-group-head">
                    <h4 id={`op-tier-heading-${group().tier}`} class="op-tier-group-title">{tk(group().heading)}</h4>
                    <TierChip tier={group().tier} />
                  </header>
                  <Show when={group().note}>
                    <p class="op-tier-group-note">{tk(group().note)}</p>
                  </Show>
                  <div class="op-grid">
                    <For each={group().ops} keyed={(o) => o.id}>{(op) => <Card op={op} />}</For>
                  </div>
                </section>
              )}
            </For>
          </Show>
        </Show>
      </div>
    </section>
  );
}
