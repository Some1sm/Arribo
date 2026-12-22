/** The gear button and its popover: language, theme, animations, nerd mode and page extras. */
import type { JSX } from '@solidjs/web';
import { createSignal, For, onSettled } from 'solid-js';
import { OverlayCoordinator } from '../a11y/overlays';
import { LANG_LABELS, LANGS, lang, setLang, t, type Lang } from '../i18n/runtime';
import { nerdMode, reducedMotion, toggleNerdMode, toggleReducedMotion, toggleTheme } from '../settings';
import { GearIcon, MoonIcon, MotionOffIcon, MotionOnIcon, SunIcon } from './icons';

export interface SettingsMenuProps {
  /** The home page's buttons are `btn-*-toggle`, the other pages' `btn-page-*-toggle`. */
  idPrefix: 'btn' | 'btn-page';
  themeTitle: string;
  themeAria: string;
  /** More `.header-settings-row`s, between the animations and the nerd-mode rows. */
  children?: JSX.Element;
}

export function SettingsMenu(props: SettingsMenuProps) {
  const [open, setOpen] = createSignal(false);
  let wrap!: HTMLDivElement;
  let button!: HTMLButtonElement;
  // Read in handlers: a signal write is only readable after the flush.
  let isOpen = false;
  let pointerInside = false;
  const show = (next: boolean) => {
    if (next) OverlayCoordinator.dismissAll('header-settings');
    isOpen = next;
    setOpen(next);
  };

  onSettled(() => {
    const controller = new AbortController();
    const unregister = OverlayCoordinator.register('header-settings', { isOpen: () => isOpen, close: () => show(false) });
    document.addEventListener('click', (e) => {
      if (isOpen && !e.composedPath().includes(wrap)) show(false);
    }, { signal: controller.signal });
    document.addEventListener('keydown', (e) => {
      if (e.key !== 'Escape' || !isOpen || e.defaultPrevented) return;
      e.preventDefault();
      e.stopPropagation();
      show(false);
      button.focus();
    }, { signal: controller.signal });
    return () => {
      controller.abort();
      unregister();
    };
  });

  const markPointerInside = () => {
    pointerInside = true;
    requestAnimationFrame(() => { pointerInside = false; });
  };
  const onFocusOut = (e: FocusEvent) => {
    if (!isOpen) return;
    if (e.relatedTarget instanceof Node) {
      if (!wrap.contains(e.relatedTarget)) show(false);
      return;
    }
    queueMicrotask(() => {
      if (isOpen && !pointerInside && !wrap.contains(document.activeElement)) show(false);
    });
  };

  return (
    <div class="header-settings-wrap" id="header-settings-wrap" ref={wrap} onFocusOut={onFocusOut}>
      <button type="button" class="btn-icon btn-header-settings" id="btn-header-settings" ref={button} aria-haspopup="dialog"
        aria-expanded={open() ? 'true' : 'false'} aria-controls="header-settings-menu" title={t('settings.title')} aria-label={t('settings.buttonAria')}
        onClick={() => show(!isOpen)}>
        <GearIcon />
      </button>
      <div class="header-settings-menu" id="header-settings-menu" role="dialog" aria-label={t('settings.title')} hidden={!open()}
        onPointerDown={markPointerInside} onMouseDown={markPointerInside}>
        <div class="header-settings-head">
          <span class="header-settings-title">{t('settings.title')}</span>
        </div>
        <div class="header-settings-row">
          <span class="header-settings-label">{t('settings.language')}</span>
          <select class="lang-select" data-lang-picker aria-label={t('lang.label')} title={t('lang.label')}
            onChange={(e) => {
              const select = e.currentTarget;
              void setLang(select.value as Lang).then((ok) => {
                if (!ok) select.value = lang();
              });
            }}>
            <For each={LANGS}>{(code) => <option value={code} selected={lang() === code}>{LANG_LABELS[code]}</option>}</For>
          </select>
        </div>
        <div class="header-settings-row">
          <span class="header-settings-label">{t('settings.theme')}</span>
          <button type="button" class="btn-icon btn-theme-toggle" id={`${props.idPrefix}-theme-toggle`} title={props.themeTitle} aria-label={props.themeAria}
            onClick={() => toggleTheme()}>
            <SunIcon />
            <MoonIcon />
          </button>
        </div>
        <div class="header-settings-row">
          <span class="header-settings-label">{t('settings.animations')}</span>
          <button type="button" class="btn-icon btn-motion-toggle" id={`${props.idPrefix}-motion-toggle`} data-motion-toggle
            aria-pressed={reducedMotion() ? 'true' : 'false'}
            title={reducedMotion() ? t('motion.restoreTitle') : t('motion.reduceTitle')}
            aria-label={reducedMotion() ? t('motion.restoreAria') : t('motion.reduceAria')}
            onClick={() => toggleReducedMotion()}>
            <MotionOnIcon />
            <MotionOffIcon />
          </button>
        </div>
        {props.children}
        <div class="header-settings-row">
          <div class="header-settings-label-stack">
            <span class="header-settings-label">{t('settings.nerdMode')}</span>
            <span class="header-settings-hint">{t('settings.nerdModeHint')}</span>
          </div>
          <button type="button" class={['btn-nerd-toggle', { active: nerdMode() }]} id={`${props.idPrefix}-nerd-toggle`} data-nerd-toggle
            aria-pressed={nerdMode() ? 'true' : 'false'} title={t('settings.nerdModeTitle')} aria-label={t('settings.nerdMode')}
            onClick={() => toggleNerdMode()}>
            {nerdMode() ? t('settings.on') : t('settings.off')}
          </button>
        </div>
        <div class="header-settings-links">
          <a href="/fonts" class="header-settings-link">{t('settings.sourcesLink')}</a>
          <a href="/sobre" class="header-settings-link">{t('settings.aboutLink')}</a>
        </div>
      </div>
    </div>
  );
}
