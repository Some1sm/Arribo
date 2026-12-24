/** Under "More options": the kinds of transport to take, the companies to leave out, and no stairs. */
import { createEffect, For, Show, untrack } from 'solid-js';
import { t } from '../../shared/i18n/runtime';
import type { Planner } from './planner';
import { isKind, KINDS } from './wishes';

export function WishFields(props: { planner: Planner }) {
  const { wishes, sheet } = untrack(() => props.planner);
  const out = (id: string) => wishes.now().without.includes(id);
  const companies = () => wishes.now().without.filter((id) => !isKind(id));
  /** The last kind stays: without any there is no trip. */
  const only = () => KINDS.filter((kind) => !out(kind)).length === 1;

  createEffect(() => sheet.options(), (open) => { if (open) void wishes.load(); });

  return (
    <fieldset class="planner-wishes">
      <legend class="planner-prefs-label">{t('plan.wishLabel')}</legend>
      <div class="planner-prefs-pills">
        <For each={KINDS}>
          {(kind) => (
            <button type="button" class={['plan-pref-pill', { active: !out(kind) }]} data-kind={kind} aria-pressed={out(kind) ? 'false' : 'true'}
              disabled={!out(kind) && only()} title={out(kind) ? t('plan.kindAdd') : t('plan.kindDrop')} onClick={() => wishes.toggle(kind)}>
              <span>{t(`plan.kind.${kind}`)}</span>
            </button>
          )}
        </For>
      </div>
      <div class="setting-field">
        <label for="plan-without" class="setting-label">{t('plan.withoutLabel')}</label>
        <select id="plan-without" class="planner-select" onChange={(e) => {
          const id = e.currentTarget.value;
          e.currentTarget.value = '';
          if (id && !out(id)) wishes.toggle(id);
        }}>
          <option value="">{t('plan.withoutChoose')}</option>
          <For each={wishes.companies()}>
            {(company) => <option value={company.id} disabled={out(company.id)}>{company.name}</option>}
          </For>
        </select>
      </div>
      <Show when={companies().length}>
        <ul class="planner-without-list">
          <For each={companies()}>
            {(id) => (
              <li>
                <button type="button" class="planner-without-chip" title={t('plan.withoutRemove', { name: wishes.nameOf(id) })}
                  aria-label={t('plan.withoutRemove', { name: wishes.nameOf(id) })} onClick={() => wishes.toggle(id)}>
                  {wishes.nameOf(id)} <span aria-hidden="true">✕</span>
                </button>
              </li>
            )}
          </For>
        </ul>
      </Show>
      <label class="planner-step-free">
        <input type="checkbox" id="plan-step-free" checked={wishes.now().stepFree} onChange={(e) => wishes.set({ stepFree: e.currentTarget.checked })} />
        <span>
          <strong>{t('plan.stepFree')}</strong>
          <span class="planner-step-free-note">{t('plan.stepFreeNote')}</span>
        </span>
      </label>
    </fieldset>
  );
}
