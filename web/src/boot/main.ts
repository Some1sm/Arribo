import { getStoredTheme, initialLang } from '../shared/preferences';
import { boot, type BootFiles } from './boot';

/** Put in front of this script by scripts/prerender.mjs, from the build's manifest. */
declare const __BOOT_FILES__: BootFiles;

const { page = '', ns = '' } = (document.currentScript as HTMLScriptElement).dataset;
boot(__BOOT_FILES__, page, ns.split(' '), getStoredTheme(), initialLang());
