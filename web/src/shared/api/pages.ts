/** The pages the server writes, read as HTML: timetables, and nothing live. */
import { LatestRequest } from './client';

export interface PageFacts {
  title: string;
  article: HTMLElement;
}

export function parsePage(html: string): PageFacts | null {
  const doc = new DOMParser().parseFromString(html, 'text/html');
  const article = doc.getElementById('facts');
  return article ? { title: doc.title, article: document.adoptNode(article) } : null;
}

/** `path` is the address the page turned out to be at: an old one leads to the present one. */
export async function fetchPage(path: string, request = new LatestRequest()): Promise<(PageFacts & { path: string }) | null> {
  const { text, url } = await request.text(path, { timeoutMs: 8000 });
  const page = parsePage(text);
  return page && { ...page, path: new URL(url || path, window.location.origin).pathname };
}
