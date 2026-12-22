/** The top bar: line count, global search, favourites, notices and every setting. */
import { onSettled } from 'solid-js';
import { locale, t } from '../../../shared/i18n/runtime';
import { isApplePlatform } from '../../../shared/platform';
import { AppHeader, NavLink } from '../../../shared/ui/Header';
import { SearchBox } from '../landing/SearchBox';
import { catalog } from '../state/catalog';
import { openLinePicker, openNotices, openZonePicker } from '../state/dialogs';
import { favorites } from '../state/favorites';
import { reordering, toggleReorder } from '../state/reorder';
import { goHome, routeNow } from '../state/route';
import { soundEnabled, toggleSound } from '../state/sound';

function SettingsRows() {
  return (
    <>
      <div class="header-settings-row">
        <span class="header-settings-label">{t('settings.sound')}</span>
        <button type="button" class="btn-icon" id="btn-sound" aria-pressed={soundEnabled() ? 'true' : 'false'} title={t('index.soundTitle')} aria-label={t('index.soundAria')}
          onClick={() => toggleSound()}>
          <svg id="sound-icon-off" style={{ display: soundEnabled() ? 'none' : 'block' }} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
            <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
            <line x1="23" y1="9" x2="17" y2="15" />
            <line x1="17" y1="9" x2="23" y2="15" />
          </svg>
          <svg id="sound-icon-on" class={{ 'u-hidden': !soundEnabled() }} style={{ display: soundEnabled() ? 'block' : 'none' }} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
            <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
            <path d="M19.07 4.93a10 10 0 0 1 0 14.14M15.54 8.46a5 5 0 0 1 0 7.07" />
          </svg>
        </button>
      </div>
      <div class="header-settings-row header-settings-row-reorder">
        <span class="header-settings-label">{t('settings.sectionOrder')}</span>
        <button type="button" class="btn-reorder-cards" id="btn-reorder-cards" aria-pressed={reordering() ? 'true' : 'false'} title={t('line.reorderTitle')}
          onClick={() => toggleReorder()}>
          <span>{reordering() ? t('line.reorderDone') : t('line.reorderBtn')}</span>
        </button>
      </div>
    </>
  );
}

/** To the starred lines, else the starred stops, else the map to find some. */
function showFavorites(): void {
  if (routeNow().line) goHome();
  const id = favorites.lines().length ? 'landing-favorite-lines-section' : favorites.stops().length ? 'landing-favorites-section' : null;
  if (!id) return openZonePicker();
  // After the landing page is back on screen.
  requestAnimationFrame(() => document.getElementById(id)?.scrollIntoView({ behavior: 'smooth', block: 'center' }));
}

export function HomeHeader() {
  const count = () => favorites.count();

  onSettled(() => {
    // The logo goes to the landing page without loading anything again.
    const logo = document.getElementById('header-logo-group');
    const home = (e: Event) => {
      e.preventDefault();
      goHome();
    };
    const shortcut = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.key.toLowerCase() !== 'k') return;
      e.preventDefault();
      openLinePicker();
    };
    logo?.addEventListener('click', home);
    document.addEventListener('keydown', shortcut);
    return () => {
      logo?.removeEventListener('click', home);
      document.removeEventListener('keydown', shortcut);
    };
  });

  return (
    <AppHeader
      logoTitle={t('index.homeTitle')}
      middle={(
        <>
          <div class="telemetry-beacon">
            <span class="beacon-pulse">
              <span class="beacon-pulse-ring" />
              <span class="beacon-pulse-dot" />
            </span>
            <span><span>{t('beacon.live')}</span> • <strong id="header-lines-count">{t('header.linesCount', { n: catalog().picker.length.toLocaleString(locale()) })}</strong></span>
          </div>
          <div class="global-search-container">
            <SearchBox id="global-search-input" class="global-search-input" listId="search-results-dropdown" listClass="search-results-dropdown"
              placeholder={t('index.globalSearchPlaceholder')} ariaLabel={t('index.globalSearchAria')}
              icon={<svg class="search-icon-svg" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="11" cy="11" r="8" /><line x1="21" y1="21" x2="16.65" y2="16.65" /></svg>}
              hint={<span class="search-shortcut-hint"><kbd>{isApplePlatform() ? '⌘' : 'Ctrl'}</kbd><kbd>K</kbd></span>} />
          </div>
        </>
      )}
      nav={(
        <>
          <NavLink href="/plan" class="planner-btn" id="btn-header-planner" title={t('index.headerPlannerTitle')} label={t('hero.planner')} icon="compass" />
          <NavLink href="/dades" class="journalism-btn" id="btn-open-journalism" title={t('index.headerDadesTitle')} label={t('index.headerDades')} icon="bars" />
        </>
      )}
      actions={(
        <>
          <button type="button" class="btn-header-nav favorites-btn" id="btn-header-favorites" hidden={!count()} title={t('index.headerFavsTitle')} onClick={showFavorites}>
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2" /></svg>
            <span id="header-favs-count-text">{count() ? t('stopFeat.favCount', { n: count() }) : t('stopFeat.favLabel')}</span>
          </button>
          <button type="button" class="btn-header-nav incidents-btn" id="btn-open-incidents" title={t('index.headerIncidentsTitle')} onClick={() => openNotices()}>
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z" /><line x1="12" y1="9" x2="12" y2="13" /><line x1="12" y1="17" x2="12.01" y2="17" /></svg>
            <span id="incidents-count-text">{t('banner.notices')}</span>
          </button>
        </>
      )}
      settings={{ idPrefix: 'btn', themeTitle: t('index.themeToggleTitle'), themeAria: t('index.themeToggleAria'), children: <SettingsRows /> }}
    />
  );
}
