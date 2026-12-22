/** The top bar of every page: brand, navigation, page actions and the settings menu. */
import type { JSX } from '@solidjs/web';
import { Show } from 'solid-js';
import { t } from '../i18n/runtime';
import { BarsIcon, BusMark, ChartIcon, CompassIcon, MapIcon } from './icons';
import { SettingsMenu, type SettingsMenuProps } from './SettingsMenu';

export interface AppHeaderProps {
  /** Added to `app-header`: `observatori-header`, `plan-header`. */
  class?: string;
  logoTitle: string;
  /** The small label after the brand. */
  pill?: string;
  pillId?: string;
  /** Between the brand and the actions (the home page's beacon and search). */
  middle?: JSX.Element;
  /** Links inside `nav.header-nav`: <NavLink>s. */
  nav: JSX.Element;
  /** Buttons between the navigation and the settings menu. */
  actions?: JSX.Element;
  settings: SettingsMenuProps;
}

export function AppHeader(props: AppHeaderProps) {
  return (
    <header class={['app-header', props.class]}>
      <div class="header-container">
        <a href="/" class="brand-title-wrap" id="header-logo-group" title={props.logoTitle}>
          <div class="brand-mark-box" id="header-line-badge">
            <BusMark />
          </div>
          <span>Arribo!</span>
          <Show when={props.pill}><span class="brand-badge-pill" id={props.pillId}>{props.pill}</span></Show>
        </a>
        {props.middle}
        <div class="header-actions">
          <nav class="header-nav" aria-label={t('common.primaryNavAria')}>{props.nav}</nav>
          {props.actions}
          <SettingsMenu {...props.settings} />
        </div>
      </div>
    </header>
  );
}

export interface NavLinkProps {
  href: string;
  title: string;
  label: string;
  id?: string;
  /** `map-btn`, `planner-btn`, `journalism-btn`. */
  class?: string;
  icon?: 'map' | 'compass' | 'chart' | 'bars';
}

const ICONS = { map: MapIcon, compass: CompassIcon, chart: ChartIcon, bars: BarsIcon };

export function NavLink(props: NavLinkProps) {
  return (
    <a href={props.href} class={['btn-header-nav', props.class, 'u-link-plain']} id={props.id} title={props.title}>
      {props.icon ? ICONS[props.icon]() : null}
      <span>{props.label}</span>
    </a>
  );
}
