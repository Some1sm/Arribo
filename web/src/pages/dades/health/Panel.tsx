/** "Estat de les dades i telemetria" (nerd mode). */
import { createMemo, For, Show } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import { ActivityIcon } from '../shell/icons';
import type { LineColors } from '../common/colors';
import { LineBadge } from '../common/LineBadge';
import { clock } from '../common/text';
import type { Item, Panel } from './items';

function Row(props: { item: Item }) {
  return (
    <div class={`data-health-item dh-${props.item.tone}`}>
      <div class="data-health-header">
        <span class="data-health-title">
          <span class="dh-dot" aria-hidden="true" />
          <span>{props.item.title}</span>
        </span>
        <span class={['data-health-badge', props.item.badge]}>{props.item.badgeText}</span>
      </div>
      <p class="data-health-desc">{props.item.text}</p>
    </div>
  );
}

/** The published timetables that need a look, whatever operator is chosen (nerd mode). */
export function TimetablesPanel(props: { panel: Panel | null }) {
  return (
    <Show when={props.panel}>
      {(panel) => (
        <section class="data-health-card nerd-only" aria-labelledby="timetables-title">
          <div class="data-health-header">
            <div>
              <h3 id="timetables-title" class="data-health-title">{t('dades.ttTitle')}</h3>
              <p class="data-health-subtitle">{t('dades.ttSubtitle')}</p>
            </div>
          </div>
          <div class="dh-body">
            <p class={`dh-summary dh-${panel().summary.tone}`}>
              <span class="dh-dot" aria-hidden="true" />
              {panel().summary.text}
            </p>
            <div class="dh-list">
              <For each={panel().items}>{(item) => <Row item={item} />}</For>
            </div>
          </div>
        </section>
      )}
    </Show>
  );
}

export function DataHealthPanel(props: { panel: Panel | null; colors: LineColors }) {
  // The clock says when the figures on screen were drawn.
  const drawnAt = createMemo(() =>
    props.panel ? clock(new Date(), 8) : '--:--:--',
  );
  return (
    <section class="data-health-card nerd-only" id="data-health-container" aria-labelledby="data-health-title">
      <div class="data-health-header">
        <div class="data-health-header-left">
          <ActivityIcon />
          <div>
            <h3 id="data-health-title" class="data-health-title">{t('dades.dhTitle')}</h3>
            <p class="data-health-subtitle">{t('dades.dhSubtitle')}</p>
          </div>
        </div>
        <div id="data-health-timestamp" class="data-health-timestamp">{drawnAt()}</div>
      </div>
      <div id="data-health-grid" class="dh-body" aria-live="polite" aria-busy={props.panel ? 'false' : 'true'}>
        <Show
          when={props.panel}
          fallback={
            <div class="u-state-box-sm u-grid-span-full">
              <span class="loading-spinner-inline" /> <span>{t('dades.dhLoading')}</span>
            </div>
          }
        >
          {(panel) => (
            <>
              <p class={`dh-summary dh-${panel().summary.tone}`}>
                <span class="dh-dot" aria-hidden="true" />
                {panel().summary.text}
              </p>
              <div class={['dh-list', { 'dh-cols-3': panel().threeColumns }]}>
                <For each={panel().items}>{(item) => <Row item={item} />}</For>
              </div>
              <Show when={panel().fleet}>
                {(fleet) => (
                  <div class="dh-fleet">
                    <Row item={fleet().item} />
                    <Show when={fleet().lines.length}>
                      <div class="dh-lines">
                        <For each={fleet().lines}>
                          {(line) => (
                            <div class={['dh-line', { 'has-gap': line.gap }]}>
                              <LineBadge class="dh-line-code" code={line.code} colors={props.colors} />
                              <span class="dh-line-count">{line.count ?? t('dades.dhFleetLineNoData')}</span>
                              <Show when={line.note}>
                                <span class="dh-line-note">{line.note}</span>
                              </Show>
                            </div>
                          )}
                        </For>
                      </div>
                    </Show>
                  </div>
                )}
              </Show>
            </>
          )}
        </Show>
      </div>
    </section>
  );
}
