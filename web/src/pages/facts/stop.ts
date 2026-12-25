/** The live part of a stop's page: its first board, the button that saves it. Returns the cleanup. */
import { render } from '@solidjs/web';
import { createFavorites } from '../../shared/stops/favorites';
import { LANG_EVENT, t } from '../../shared/i18n/runtime';
import { Board, createBoard } from './Board';

export function startStop(article: HTMLElement): () => void {
  const slug = article.dataset.slug ?? '';
  const place = article.querySelector<HTMLElement>('#facts-board');
  const actions = article.querySelector<HTMLElement>('#facts-actions');
  const favorites = createFavorites();
  const name = article.querySelector('h1')?.textContent ?? slug;

  const save = document.createElement('button');
  save.type = 'button';
  save.className = 'btn btn-secondary facts-save';
  const label = () => {
    const on = favorites.isFavoriteStop(`p:${slug}`);
    save.setAttribute('aria-pressed', String(on));
    save.textContent = `${on ? '★' : '☆'} ${t(on ? 'facts.saved' : 'facts.save')}`;
  };
  save.addEventListener('click', () => {
    const lines = [...article.querySelectorAll<HTMLElement>('.facts-dir[data-ref]')].map((el) => ({
      id: el.dataset.ref, lineRef: el.dataset.ref, code: el.querySelector('.facts-badge')?.textContent ?? '',
    }));
    favorites.toggleStop(`p:${slug}`, name, lines.filter((l, i) => lines.findIndex((o) => o.id === l.id) === i), slug);
    // The list of favourites answers after this task.
    queueMicrotask(label);
  });
  label();
  // The texts of the page's language can come after the button.
  document.addEventListener(LANG_EVENT, label);
  actions?.prepend(save);
  const unsave = () => {
    document.removeEventListener(LANG_EVENT, label);
    save.remove();
  };

  if (!place) return unsave;
  const board = createBoard(slug, article);
  let dispose = () => {};
  // What the server wrote stays until there is something newer.
  void board.first.then(() => {
    place.replaceChildren();
    dispose = render(() => Board({ board }), place);
  });
  return () => {
    unsave();
    board.stop();
    dispose();
  };
}
