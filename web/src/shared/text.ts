/** Escaping and safe values for the few places that build HTML strings (map popups). */

export function esc(value: unknown): string {
  if (value === null || value === undefined) return '';
  return String(value)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

/** An http(s) or same-origin URL, escaped; `#` for anything else. */
export function safeUrl(value: unknown): string {
  const str = String(value || '').trim();
  if (/^https?:\/\//i.test(str)) return esc(str);
  if (/^\//.test(str) && !str.startsWith('//')) return esc(str);
  return '#';
}

/**
 * An operator's notice as plain text that keeps its lines: `<br>`, paragraphs and list items
 * end one, and several blank ones become one. Only ever shown as text (`white-space: pre-line`).
 */
export function noticeText(value: unknown): string {
  if (!value) return '';
  let text = String(value).replace(/\r\n?/g, '\n').replace(/<br\s*\/?>|<\/(p|div|li|h\d)\s*>/gi, '\n');
  if (text.includes('&') || text.includes('<')) {
    const decoder = document.createElement('textarea');
    decoder.innerHTML = text;
    text = decoder.value.replace(/&middot;/gi, '·').replace(/<[^>]*>?/g, ' ');
  }
  return text.replace(/[^\S\n]+/g, ' ').replace(/ ?\n ?/g, '\n').replace(/\n{3,}/g, '\n\n').trim();
}
