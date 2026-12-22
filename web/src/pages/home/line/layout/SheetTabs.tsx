/** Phones: the three sections of the bottom sheet (departures, timetable, stops). */
import { createEffect, createSignal, For } from 'solid-js';
import { t } from '../../../../shared/i18n/runtime';

const TABS = ['departures', 'schedule', 'stops'] as const;
type Tab = (typeof TABS)[number];
const LABELS = { departures: 'mobile.tabDepartures', schedule: 'mobile.tabSchedule', stops: 'mobile.tabStops' } as const;
const CONTROLS: Partial<Record<Tab, string>> = { departures: 'departures-list-container', schedule: 'line-schedule-card' };

export function SheetTabs() {
  const [tab, setTab] = createSignal<Tab>((document.body.dataset.mobileSheetTab as Tab) || 'departures');
  const buttons: Partial<Record<Tab, HTMLButtonElement>> = {};

  createEffect(tab, (value) => { document.body.dataset.mobileSheetTab = value; });

  const onKeyDown = (e: KeyboardEvent) => {
    const i = TABS.indexOf((e.target as HTMLElement).dataset.sheetTab as Tab);
    const n = TABS.length;
    const next = ({ ArrowRight: (i + 1) % n, ArrowLeft: (i - 1 + n) % n, Home: 0, End: n - 1 } as Record<string, number>)[e.key];
    if (i < 0 || next === undefined) return;
    e.preventDefault();
    const value = TABS[next]!;
    setTab(value);
    buttons[value]?.focus();
  };

  return (
    <div class="mobile-sheet-tabs" id="mobile-sheet-tabs">
      <div class="mobile-sheet-tabs-inner" role="tablist" aria-label={t('mobile.sheetTabsAria')} onKeyDown={onKeyDown}>
        <For each={TABS}>
          {(name) => (
            <button
              type="button"
              class={['mobile-sheet-tab', { active: tab() === name }]}
              role="tab"
              aria-selected={tab() === name ? 'true' : 'false'}
              tabindex={tab() === name ? '0' : '-1'}
              data-sheet-tab={name}
              aria-controls={CONTROLS[name]}
              ref={(el) => { buttons[name] = el; }}
              onClick={() => setTab(name)}
            >
              {t(LABELS[name])}
            </button>
          )}
        </For>
      </div>
    </div>
  );
}
