/** Build only: the Catalan HTML of every page, put into the entry HTML by scripts/prerender.mjs. */
import { renderToString, type JSX } from '@solidjs/web';
import { initI18n, type Namespace } from '../shared/i18n/runtime';

const modules = import.meta.glob<{ namespaces: readonly Namespace[]; default: () => JSX.Element }>('./*/Page.tsx', { eager: true });

export const pages: Record<string, string> = {};
for (const [path, page] of Object.entries(modules)) {
  void initI18n(page.namespaces);
  const name = path.split('/')[1]!;
  pages[name === 'home' ? 'index' : name] = renderToString(() => <page.default />);
}
