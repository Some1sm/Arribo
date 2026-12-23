/** `#disruptions-modal-backdrop`: the service notices, with those of the open train line first. */
import { createEffect, createMemo, createSignal, For, Show, untrack } from 'solid-js';
import { isAbortError, LatestRequest } from '../../../shared/api/client';
import { isKey, lang as pageLang, t } from '../../../shared/i18n/runtime';
import { Dialog } from '../../../shared/ui/Dialog';
import { BusMark } from '../../../shared/ui/icons';
import { closeNotices, noticesQuery } from '../state/dialogs';
import { favorites } from '../state/favorites';
import { lineViewNow } from '../state/line';
import { groupNotices, lineKey, prepareNotices, type Notice, type NoticeGroups, type PreparedNotice } from './disruptions';

type Load = { status: 'loading' } | { status: 'ready'; notices: readonly PreparedNotice[] } | { status: 'error'; error: string };

interface RailAlert {
  header?: string;
  title?: string;
  description?: string;
  lines?: string[];
  url?: string;
  agencyId?: string;
  kind?: string | null;
  lang?: string | null;
  today?: boolean;
}

/** The open line's own alerts come with its data. */
function lineAlerts(): Notice[] {
  const data = lineViewNow()?.data;
  const alerts = data?.railAlerts;
  if (!data || !Array.isArray(alerts)) return [];
  return (alerts as RailAlert[]).map((a) => ({
    title: a.header || a.title || '',
    description: a.description || '',
    affectedLines: a.lines?.length ? a.lines.join(', ') : data.code || '',
    affectedCities: data.agency || '',
    url: a.url || '',
    active: true,
    agencyId: a.agencyId ?? data.agencyId,
    // One that names only stations of the line is of the line too.
    lines: [...(a.lines ?? []), data.code],
    kind: a.kind,
    lang: a.lang,
    today: a.today,
  }));
}

/** The open line and the starred ones. */
function myLines(): Set<string> {
  const open = lineViewNow()?.data;
  const keys = favorites.lines().map((l) => lineKey(l.agencyId, l.code || l.id));
  if (open) keys.push(lineKey(open.agencyId, open.code ?? open.lineId ?? open.id));
  return new Set(keys);
}

const kindText = (kind: string) => {
  const key = `notices.kind.${kind}`;
  return isKey(key) ? (t as (k: string) => string)(key) : '';
};

function Card(props: { notice: PreparedNotice }) {
  const lang = () => props.notice.lang || undefined;
  const foreign = () => props.notice.lang && props.notice.lang !== pageLang();
  return (
    <div class="disruption-item-card">
      <div class="disruption-header-row">
        <span class="disruption-title" lang={lang()}>⚠️ {props.notice.title}{foreign() ? ` [${props.notice.lang.toUpperCase()}]` : ''}</span>
        <Show when={kindText(props.notice.kind)}><span class="disruption-tag disruption-tag--kind">{kindText(props.notice.kind)}</span></Show>
        <Show when={props.notice.operator}><span class="disruption-tag">{props.notice.operator}</span></Show>
      </div>
      <Show when={props.notice.lines}>
        <div class="disruption-lines-badge">
          <Show when={props.notice.rail} fallback={<BusMark />}>
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="4" y="3" width="16" height="16" rx="2" /><path d="M4 11h16M12 3v8m-4 8-2 3m10 0-2-3" /></svg>
          </Show>{' '}
          {props.notice.lines}
        </div>
      </Show>
      <Show when={props.notice.stops}><div class="disruption-affected-stops">🚏 {props.notice.stops}</div></Show>
      <Show when={props.notice.description}><div class="disruption-body-text" lang={lang()}>{props.notice.description}</div></Show>
    </div>
  );
}

const Cards = (props: { of: readonly PreparedNotice[] }) => <For each={props.of}>{(notice) => <Card notice={notice} />}</For>;

/** What the visitor's lines and today have, open; the rest closed, by operator. */
function Groups(props: { of: NoticeGroups }) {
  return (
    <>
      <Show when={props.of.mine.length}><h4 class="notice-group-title">{t('notices.mine')}</h4><Cards of={props.of.mine} /></Show>
      <Show when={props.of.today.length}><h4 class="notice-group-title">{t('notices.today')}</h4><Cards of={props.of.today} /></Show>
      <Show when={props.of.others.length}>
        <h4 class="notice-group-title">{t('notices.others')}</h4>
        <For each={props.of.others}>
          {(group) => (
            <details class="notice-group">
              <summary>{group.operator || t('notices.others')} <span class="notice-group-count">{group.notices.length}</span></summary>
              <Cards of={group.notices} />
            </details>
          )}
        </For>
      </Show>
    </>
  );
}

export function NoticesDialog() {
  const [load, setLoad] = createSignal<Load>({ status: 'loading' });
  const [query, setQuery] = createSignal('');
  const request = new LatestRequest();
  let input!: HTMLInputElement;
  let timer: ReturnType<typeof setTimeout> | undefined;

  const fetchNotices = async () => {
    setLoad({ status: 'loading' });
    try {
      const res = await request.json<{ disruptions?: Notice[] }>('/api/disruptions');
      const rail = lineAlerts();
      const seen = new Set(rail.map((a) => `${a.title}|${a.description}`));
      const merged = [...rail];
      for (const d of res.disruptions ?? []) {
        const key = `${d.title || ''}|${d.description || ''}`;
        if (seen.has(key)) continue;
        seen.add(key);
        merged.push(d);
      }
      setLoad({ status: 'ready', notices: prepareNotices(merged) });
    } catch (err) {
      if (!isAbortError(err)) setLoad({ status: 'error', error: (err as Error).message });
    }
  };

  const open = createMemo(() => noticesQuery() !== null);
  createEffect(
    open,
    (isOpen) => {
      if (!isOpen) return undefined;
      const asked = untrack(noticesQuery);
      if (asked) input.value = asked;
      setQuery(input.value);
      void fetchNotices();
      return () => {
        clearTimeout(timer);
        request.cancel();
      };
    },
  );

  const found = createMemo(() => {
    const state = load();
    if (state.status !== 'ready') return [];
    const q = query().toLowerCase().trim();
    return q ? state.notices.filter((n) => n.searchText.includes(q)) : state.notices;
  });
  /** Null while searching: then one list. */
  const groups = createMemo(() => (query().trim() || !open() ? null : groupNotices(found(), untrack(myLines))));
  const message = () => {
    const state = load();
    if (state.status === 'loading') return t('app.disruptionsLoading');
    if (state.status === 'error') return t('app.disruptionsError', { err: state.error });
    return found().length ? null : t('app.disruptionsEmpty');
  };

  return (
    <Dialog open={open()} onClose={closeNotices} id="disruptions-modal-backdrop" aria-labelledby="disruptions-modal-title" initialFocus={() => input}>
      <div class="modal-card modal-card-disruptions">
        <button type="button" class="modal-close-btn" id="disruptions-modal-close-btn" aria-label={t('common.close')} onClick={closeNotices}>×</button>

        <div class="line-picker-header modal-header-compact">
          <div class="target-badge target-badge-disruptions">{t('disruptions.badge')}</div>
          <h3 class="line-picker-title" id="disruptions-modal-title">{t('disruptions.title')}</h3>
          <p class="line-picker-subtitle">{t('disruptions.subtitle')}</p>
        </div>

        <div class="line-picker-search-bar modal-search-bar-spaced">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" aria-hidden="true"><circle cx="11" cy="11" r="8" /><line x1="21" y1="21" x2="16.65" y2="16.65" /></svg>
          <input ref={input} type="text" id="disruptions-search-input" class="line-picker-search-input" placeholder={t('disruptions.searchPlaceholder')} autocomplete="off"
            onInput={(e) => {
              const value = e.currentTarget.value;
              clearTimeout(timer);
              if (!value.trim()) setQuery(value);
              else timer = setTimeout(() => setQuery(value), 120);
            }} />
        </div>

        <div class="modal-body modal-body-scroll" id="disruptions-list-container">
          <Show when={open()}>
            <Show
              when={message()}
              fallback={(
                <Show when={groups()} fallback={<Cards of={found()} />}>
                  {(g) => <Groups of={g()} />}
                </Show>
              )}
            >
              <div class="u-state-box">{message()}</div>
            </Show>
          </Show>
        </div>
      </div>
    </Dialog>
  );
}
