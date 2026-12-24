/** The search form: both endpoints, preference, search, and the collapsible options. */
import type { JSX } from '@solidjs/web';
import { onSettled, untrack } from 'solid-js';
import { t } from '../../shared/i18n/runtime';
import { JourneyLibrary } from '../../shared/journeys/JourneyLibrary';
import { EndpointField } from './EndpointField';
import { ArrowDownIcon, BoltIcon, CalendarIcon, ClockIcon, CogIcon, FlagIcon, NoTransferIcon, SearchIcon, SwapIcon, WalkerIcon, WalkPrefIcon } from './icons';
import type { Planner } from './planner';
import type { Preference, TimeMode } from './query';
import { WishFields } from './WishFields';

const two = (n: number) => String(n).padStart(2, '0');

export function TripForm(props: { planner: Planner }) {
  const planner = untrack(() => props.planner);
  const { sheet, endpoints } = planner;

  // Today and now in the device's clock, until the visitor picks another moment.
  onSettled(() => {
    const now = new Date();
    const { time, date } = endpoints.refs;
    if (time && !time.value) time.value = `${two(now.getHours())}:${two(now.getMinutes())}`;
    if (date && !date.value) date.value = `${now.getFullYear()}-${two(now.getMonth() + 1)}-${two(now.getDate())}`;
  });

  const arriving = () => planner.timeMode() === 'arrive';
  /** How many options are not as they were. */
  const changed = () => planner.wishes.count(planner.wishes.now()) + (planner.timeMode() === 'now' ? 0 : 1);

  const pref = (value: Preference, title: string, icon: () => JSX.Element, label: string) => (
    <button type="button" class={['plan-pref-pill', { active: planner.preference() === value }]} data-pref={value}
      aria-pressed={planner.preference() === value ? 'true' : 'false'} title={title} onClick={() => planner.setPreference(value)}>
      {icon()}
      <span>{label}</span>
    </button>
  );
  // Neither the tabs nor the hour and date search: a search closes these options, and there may
  // be more to set. The search button does.
  const timeTab = (mode: TimeMode, id: string, icon: () => JSX.Element, label: string) => (
    <button type="button" class={['plan-time-tab', { active: planner.timeMode() === mode }]} id={id} data-time-mode={mode}
      aria-pressed={planner.timeMode() === mode ? 'true' : 'false'} onClick={() => planner.timeMode.set(mode)}>
      {icon()}
      <span>{label}</span>
    </button>
  );

  return (
    <div class="planner-form-container plan-form-bare">
      <EndpointField planner={planner} side="origin" />

      <div class="plan-swap-row">
        <button type="button" class="btn-planner-swap" id="btn-page-planner-swap" title={t('plan.swapTitle')} aria-label={t('plan.swapTitle')}
          onClick={() => endpoints.swap()}>
          <SwapIcon />
        </button>
      </div>

      <EndpointField planner={planner} side="dest" />

      <div class="planner-prefs-container">
        <span class="planner-prefs-label">{t('plan.prefLabel')}</span>
        <div class="planner-prefs-pills" id="planner-prefs-group">
          {pref('fastest', t('plan.prefFastestTitle'), BoltIcon, t('plan.prefFastest'))}
          {pref('least_walking', t('plan.prefLeastWalkTitle'), WalkPrefIcon, t('plan.prefLeastWalk'))}
          {pref('direct_only', t('plan.prefDirectTitle'), NoTransferIcon, t('plan.prefDirect'))}
        </div>
      </div>

      <button type="button" class="btn-planner-search plan-search-submit-btn" id="btn-page-planner-search" onClick={() => void planner.search()}>
        <SearchIcon />
        <span>{t('plan.searchBtn')}</span>
      </button>

      <div class="planner-options-toggle-bar" id="planner-options-toggle-bar">
        <button type="button" class={['btn-toggle-secondary-options', { 'is-open': sheet.options() }]} id="btn-toggle-secondary-options"
          aria-expanded={sheet.options() ? 'true' : 'false'} title={t('plan.moreOptionsTitle')} onClick={() => sheet.toggleOptions()}>
          <span class="plan-options-toggle-label">
            <CogIcon />
            <span id="label-secondary-toggle">{sheet.options() ? t('plan.lessOptions') : t('plan.moreOptions')}{changed() ? ` (${changed()})` : ''}</span>
          </span>
          <ArrowDownIcon />
        </button>
      </div>

      <div class={['planner-secondary-options', { 'is-collapsed': !sheet.options() }]} id="planner-secondary-options" ref={(el) => { sheet.refs.options = el; }}>
        <div class="planner-time-container">
          <div class="planner-time-toggle-row">
            <span class="planner-prefs-label">{t('plan.timeLabel')}</span>
            <div class="planner-time-tabs" id="planner-time-tabs">
              {timeTab('now', 'btn-time-now', ClockIcon, t('plan.timeNow'))}
              {timeTab('future', 'btn-time-future', CalendarIcon, t('plan.timeFuture'))}
              {timeTab('arrive', 'btn-time-arrive', FlagIcon, t('plan.timeArrive'))}
            </div>
          </div>
          <div class="planner-time-inputs u-hidden" id="planner-time-inputs" style={planner.timeMode() !== 'now' ? 'display:block' : undefined}>
            <div class="planner-time-inputs-grid">
              <div class="time-field-wrapper">
                <label for="plan-time-val" class="time-field-label">{t('plan.hourLabel')}</label>
                <input type="time" id="plan-time-val" required class="planner-native-input" aria-label={t(arriving() ? 'plan.hourAriaArrive' : 'plan.hourAria')}
                  ref={(el) => { endpoints.refs.time = el; }} />
              </div>
              <div class="time-field-wrapper">
                <label for="plan-date-val" class="time-field-label">{t('plan.dateLabel')}</label>
                <input type="date" id="plan-date-val" class="planner-native-input" aria-label={t(arriving() ? 'plan.dateAriaArrive' : 'plan.dateAria')}
                  ref={(el) => { endpoints.refs.date = el; }} />
              </div>
            </div>
          </div>
        </div>

        <WishFields planner={planner} />

        <div class="planner-walking-settings">
          <div class="walking-settings-header">
            <WalkerIcon />
            <span>{t('plan.walkSettingsTitle')}</span>
          </div>
          <div class="walking-settings-grid">
            <div class="setting-field">
              <label for="plan-walking-speed" class="setting-label">{t('plan.walkPaceLabel')}</label>
              <div class="select-wrapper">
                <select id="plan-walking-speed" class="planner-select" ref={(el) => { endpoints.refs.speed = el; }}>
                  <option value="50">{t('plan.walkSlow')}</option>
                  <option value="80" selected>{t('plan.walkNormal')}</option>
                  <option value="100">{t('plan.walkFast')}</option>
                </select>
              </div>
            </div>
            <div class="setting-field">
              <label for="plan-max-walk" class="setting-label">{t('plan.walkMaxDistLabel')}</label>
              <input id="plan-max-walk" class="planner-number-input" type="number" min="50" max="5000" step="50" value="2000"
                ref={(el) => { endpoints.refs.maxWalk = el; }} />
            </div>
          </div>
        </div>

        <section id="journey-library" class="journey-library-card" aria-label={t('plan.savedTripsAria')}>
          <JourneyLibrary current={() => (endpoints.validate() ? endpoints.trip() : null)} apply={endpoints.apply} ref={planner.setJourneys} />
        </section>
      </div>
    </div>
  );
}
