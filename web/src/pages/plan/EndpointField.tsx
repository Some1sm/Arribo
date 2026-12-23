/** Origin or destination: label, input, the location and map buttons, suggestions, error. */
import { For, onSettled, Show, untrack } from 'solid-js';
import { t } from '../../shared/i18n/runtime';
import { GpsPinIcon, TargetIcon } from './icons';
import type { Side } from './endpoints';
import type { Planner } from './planner';
import { attachSuggestions, createSuggestions } from './suggest';

export function EndpointField(props: { planner: Planner; side: Side }) {
  const planner = untrack(() => props.planner);
  const side = untrack(() => props.side);
  const origin = side === 'origin';
  const id = origin ? 'page-planner-origin' : 'page-planner-dest';
  const items = createSuggestions();
  let input!: HTMLInputElement;
  let list!: HTMLDivElement;
  const error = () => planner.endpoints.errors[side]();

  onSettled(() => attachSuggestions(planner, input, list, items));

  return (
    <div class={['planner-input-group', origin ? 'plan-origin-group' : 'plan-dest-group']}>
      <label class="planner-label" for={id}>
        <span class={['planner-dot', origin ? 'dot-origin' : 'dot-dest']} />
        <span>{t(origin ? 'plan.originLabel' : 'plan.destLabel')}</span>
      </label>
      <div class="planner-input-wrapper">
        <input type="text" id={id} class="planner-input" placeholder={t(origin ? 'plan.originPlaceholder' : 'plan.destPlaceholder')}
          autocomplete="off" role="combobox" aria-autocomplete="list" aria-expanded="false" aria-controls={`${id}-dropdown`}
          aria-invalid={error() ? 'true' : undefined} aria-describedby={error() ? `${id}-error` : undefined}
          ref={(el) => {
            input = el;
            planner.endpoints.refs[side] = el;
          }}
          onInput={(e) => {
            if (e.currentTarget.value.trim()) planner.endpoints.clearError(side);
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.defaultPrevented) void planner.search();
          }} />
        <Show when={origin}>
          <button type="button" class="btn-planner-geo btn-planner-gps" id="btn-page-planner-gps" title={t('plan.gpsTitle')}
            disabled={planner.endpoints.locating()} aria-busy={planner.endpoints.locating() ? 'true' : undefined}
            aria-label={planner.endpoints.locating() ? t('plan.gpsLoading') : undefined} onClick={() => planner.endpoints.locate()}>
            <Show when={planner.endpoints.locating()} fallback={<><GpsPinIcon /><span>GPS</span></>}>
              <span aria-hidden="true">⏳...</span>
            </Show>
          </button>
        </Show>
        <button type="button" class={['btn-planner-map-pick', { 'is-picking': planner.endpoints.pickMode() === side }]}
          id={origin ? 'btn-page-planner-pick-origin' : 'btn-page-planner-pick-dest'}
          title={t(origin ? 'plan.pickOriginTitle' : 'plan.pickDestTitle')} aria-label={t(origin ? 'plan.pickOriginTitle' : 'plan.pickDestTitle')}
          aria-pressed={planner.endpoints.pickMode() === side ? 'true' : 'false'}
          onClick={() => planner.endpoints.setPickMode(planner.endpoints.pickMode.now === side ? null : side)}>
          <TargetIcon />
        </button>
      </div>
      <div id={`${id}-dropdown`} class="planner-dropdown" role="listbox" aria-label={t('util.combobox.suggestionsLabel')} ref={list}>
        <Show when={items()}>
          {(found) => (
            <>
              <Show when={!found().stops.length && !found().streets.length}>
                <div class="planner-dropdown-empty">{t('plan.noStopsOrStreets')}</div>
              </Show>
              <For each={found().stops}>
                {(stop) => (
                  <div class="planner-dropdown-item" data-type="stop" data-stop-name={stop.name} data-stop-id={stop.id}
                    data-direction={stop.directionText || ''} data-lat={String(stop.lat ?? '')} data-lon={String(stop.lon ?? '')}>
                    <div class="planner-item-main">
                      <div class="planner-item-title">
                        <span class="planner-item-dot planner-item-dot--stop" aria-hidden="true">•</span> <span>{stop.name}</span>
                      </div>
                      <Show when={stop.directionText}>
                        <div class="planner-dir-line">
                          <span aria-hidden="true">→</span> <span>{stop.directionText}</span>
                        </div>
                      </Show>
                      <div class="planner-item-sub planner-item-zone">{stop.zone || 'Mataró'}</div>
                    </div>
                    <div class="planner-item-meta">
                      <span class="planner-item-code">#{stop.code || stop.id}</span>
                    </div>
                  </div>
                )}
              </For>
              <For each={found().streets}>
                {(street) => (
                  <div class="planner-dropdown-item" data-type="street" data-stop-name={street.name} data-lat={String(Number(street.lat) || '')}
                    data-lon={String(Number(street.lon) || '')} data-nearest-id={street.nearestStop?.id || ''}>
                    <div class="planner-item-main">
                      <div class="planner-item-title">
                        <span class="planner-item-dot planner-item-dot--street" aria-hidden="true">•</span> <span>{street.name}</span>
                      </div>
                      <div class="planner-item-sub">{street.subtitle || t('plan.streetInCity', { city: street.cityName || 'Mataró' })}</div>
                    </div>
                    <div class="planner-item-meta">
                      <span class="planner-item-badge planner-item-badge--street">{t('plan.streetBadge')}</span>
                    </div>
                  </div>
                )}
              </For>
            </>
          )}
        </Show>
      </div>
      <p id={`${id}-error`} class="planner-field-error" hidden={!error()}>{error() ? t(error()!) : ''}</p>
    </div>
  );
}
