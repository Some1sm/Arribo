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
