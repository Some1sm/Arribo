/** Build only: the Catalan HTML of every page, put into the entry HTML by scripts/prerender.mjs. */
import { renderToString, type JSX } from '@solidjs/web';
import { initI18n, LANGS, prerenderIn, type Namespace } from '../shared/i18n/runtime';
import { SkipLink } from '../shared/ui/chrome';
import { HomeFooter } from './home/chrome/HomeFooter';
import { HomeHeader } from './home/chrome/HomeHeader';

const modules = import.meta.glob<{ namespaces: readonly Namespace[]; default: () => JSX.Element }>('./*/Page.tsx', { eager: true });

export const pages: Record<string, string> = {};
/** The string namespaces of every page, for the boot script. */
export const namespaces: Record<string, string[]> = {};
for (const [path, page] of Object.entries(modules)) {
  void initI18n(page.namespaces);
  const name = path.split('/')[1]!;
  const file = name === 'home' ? 'index' : name;
  namespaces[file] = page.namespaces.map((ns) => ns.name);
  pages[file] = renderToString(() => <page.default />);
}

const HERE = '<!--facts-->';

/** The frames of the pages the server writes, in each language, with a mark where its article goes. */
export async function frames(): Promise<{ kind: string; page: string; lang: string; html: string }[]> {
  const home = modules['./home/Page.tsx']!;
  const facts = modules['./facts/Page.tsx']!;
  const out = [];
  for (const lang of LANGS) {
    void initI18n([...home.namespaces, ...facts.namespaces]);
    await prerenderIn(lang);
    const line = renderToString(() => (
      <>
        <SkipLink />
        <HomeHeader />
        <main class="app-main" id="main-content" tabindex="-1" />
        <HomeFooter />
      </>
    ));
    const text = renderToString(() => <facts.default />);
    const marked = (html: string) => html.replace(/<main[^>]*>/, (main) => main + HERE);
    out.push({ kind: 'line', page: 'index', lang, html: marked(line) });
    for (const kind of ['stop', 'town']) out.push({ kind, page: 'facts', lang, html: marked(text) });
  }
  await prerenderIn('ca');
  return out;
}
