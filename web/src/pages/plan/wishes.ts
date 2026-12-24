/** What a trip has to do without: kinds of transport, companies and stairs. */
import { fetchLines, type LinesResponse } from '../../shared/api/lines';
import { lang, t } from '../../shared/i18n/runtime';
import { box } from './box';

export const KINDS = ['train', 'metro', 'tram', 'bus'] as const;
export type Kind = (typeof KINDS)[number];

export interface Wishes {
  /** Kinds, operators' ids and companies' slugs, as /api/plan takes them. */
  without: readonly string[];
  stepFree: boolean;
}

export const NO_WISHES: Wishes = { without: [], stepFree: false };

export interface Company {
  id: string;
  name: string;
}

const isKind = (id: string): id is Kind => (KINDS as readonly string[]).includes(id);

/** As companySlug in app/planwish.go. */
export const companySlug = (name: string) =>
  name.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_|_$/g, '');

/** The companies of the catalogue, by name. Two files have the lines of many. */
export function companiesOf(catalog: LinesResponse): Company[] {
  const names = new Map<string, string>();
  for (const operator of catalog.operators) names.set(operator.id, operator.name ?? operator.id);
  const seen = new Map<string, string>();
  for (const line of catalog.lines) {
    const shared = Boolean(line.groupName && line.agency);
    const id = shared ? companySlug(line.agency!) : line.agencyId;
    if (id && !seen.has(id)) seen.set(id, (shared ? line.agency : names.get(id)) ?? id);
  }
  return [...seen].map(([id, name]) => ({ id, name })).sort((a, b) => a.name.localeCompare(b.name, lang()));
}

export function createWishes() {
  const now = box<Wishes>(NO_WISHES);
  const companies = box<Company[]>([]);
  let asked: Promise<void> | null = null;

  /** The names of the companies, the first time somebody needs them. */
  const load = () => {
    asked ??= fetchLines()
      .then((catalog) => { if (catalog) companies.set(companiesOf(catalog)); })
      .catch(() => { asked = null; });
    return asked;
  };

  return {
    now,
    companies,
    load,
    set(next: Partial<Wishes>): void {
      now.set({ ...now.now, ...next });
      if (now.now.without.some((id) => !isKind(id))) void load();
    },
    toggle(id: string): void {
      const { without } = now.now;
      now.set({ ...now.now, without: without.includes(id) ? without.filter((other) => other !== id) : [...without, id] });
    },
    nameOf: (id: string) => (isKind(id) ? t(`plan.kind.${id}`) : companies().find((c) => c.id === id)?.name ?? id.replaceAll('_', ' ')),
    count: (wishes: Wishes) => wishes.without.length + (wishes.stepFree ? 1 : 0),
  };
}

export type WishList = ReturnType<typeof createWishes>;
export { isKind };
