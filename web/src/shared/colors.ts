/** Line colours: validation, readable ink, and the one stylesheet that paints `[data-line]`. */

const HEX = /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i;

export function isHexColor(value: unknown): value is string {
  return typeof value === 'string' && HEX.test(value.trim());
}

export function safeCssColor(value: unknown, fallback = '#009485'): string {
  return isHexColor(value) ? value.trim() : fallback;
}

type Rgb = [number, number, number];

function parseHex(value: unknown): Rgb | null {
  if (!isHexColor(value)) return null;
  let h = value.trim().slice(1);
  if (h.length === 3) h = [...h].map((c) => c + c).join('');
  return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16) / 255) as Rgb;
}

function luminance(rgb: Rgb): number {
  const [r, g, b] = rgb.map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)) as Rgb;
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: Rgb, b: Rgb): number {
  const la = luminance(a);
  const lb = luminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

/** Black or white, whichever reads better on `bg`; null when `bg` is not a hex colour. */
export function chipTextColor(bg: unknown): '#000' | '#fff' | null {
  const rgb = parseHex(bg);
  if (!rgb) return null;
  const lum = luminance(rgb);
  return (lum + 0.05) / 0.05 >= 1.05 / (lum + 0.05) ? '#000' : '#fff';
}

/** `preferredHex` when it reaches 4.5:1 on `bgHex`, else near-black or white. */
export function contrastInk(bgHex: unknown, preferredHex: unknown = null): string {
  const bg = parseHex(bgHex);
  if (!bg) return '#ffffff';
  const pref = parseHex(preferredHex);
  if (pref && contrast(bg, pref) >= 4.5) return (preferredHex as string).trim();
  const dark: Rgb = [17 / 255, 19 / 255, 21 / 255];
  return contrast(bg, dark) >= contrast(bg, [1, 1, 1]) ? '#111315' : '#ffffff';
}

export interface ColoredLine {
  id?: string | number | null;
  agencyId?: string | null;
  color?: string | null;
  textColor?: string | null;
}

export function isRailLineId(id: unknown): boolean {
  return /^[a-z_]+:[^:]+$/i.test(String(id ?? ''));
}

export function lineKey(line: ColoredLine | null | undefined): string {
  return `${line?.agencyId || 'mataro'}:${line?.id ?? ''}`;
}

/** Writes the `--line-color` / `--line-ink` rule of every line into one `<style>`. */
export function applyLineColors(lines: ReadonlyArray<ColoredLine | null | undefined>): void {
  if (!Array.isArray(lines)) return;
  const quote = (s: string) => s.replace(/[\r\n]/g, ' ').replace(/["\\]/g, '\\$&');
  const rules: string[] = [];
  for (const line of lines) {
    if (!line || !isHexColor(line.color)) continue;
    const color = line.color.trim();
    const ink = contrastInk(color, isHexColor(line.textColor) ? line.textColor.trim() : null);
    rules.push(`[data-line="${quote(lineKey(line))}"]{--line-color:${color};--line-ink:${ink}}`);
  }
  let style = document.getElementById('arribo-line-colors');
  if (!style) {
    style = document.createElement('style');
    style.id = 'arribo-line-colors';
    document.head.appendChild(style);
  }
  style.textContent = rules.join('\n');
}
