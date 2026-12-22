/** The downloadable 800×420 image of the scorecard. */
import { t } from '../../../shared/i18n/runtime';
import { esc } from '../../../shared/text';
import { gradeColors, type Figures } from './figures';

function box(x: number, y: number, color: string, title: string, value: string, size: number, note: string): string {
  return `
  <rect x="${x}" y="${y}" width="345" height="100" rx="10" fill="#1e293b" stroke="${color}" stroke-width="1.5"/>
  <text x="${x + 20}" y="${y + 30}" fill="${color}" font-size="13" font-weight="bold">${esc(title)}</text>
  <text x="${x + 20}" y="${y + 62}" fill="#ffffff" font-size="${size}" font-weight="bold">${esc(value)}</text>
  <text x="${x + 20}" y="${y + 85}" fill="#94a3b8" font-size="12">${esc(note)}</text>`;
}

export function scorecardSvg(f: Figures): string {
  const grade = gradeColors(f.grade).svg;
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 420" width="800" height="420" font-family="sans-serif">
  <rect width="800" height="420" fill="#0f172a" rx="16"/>
  <text x="40" y="50" fill="#38bdf8" font-size="14" font-weight="bold" letter-spacing="1">${esc(t('dades.termSvgEyebrow'))}</text>
  <text x="40" y="85" fill="#ffffff" font-size="26" font-weight="bold">${esc(t('dades.termSvgTitle'))}</text>
  <text x="40" y="110" fill="#94a3b8" font-size="13">${esc(t('dades.termSvgSub', { h: f.hours }))}</text>
  <rect x="660" y="35" width="95" height="75" rx="10" fill="#1e293b" stroke="${grade}" stroke-width="2"/>
  <text x="707" y="58" fill="#94a3b8" font-size="11" text-anchor="middle" font-weight="bold">${esc(t('dades.termSvgGrade'))}</text>
  <text x="707" y="96" fill="${grade}" font-size="34" text-anchor="middle" font-weight="bold">${esc(f.grade)}</text>${box(40, 140, '#10b981', t('dades.termSvgChamp'), `${f.champion} (${f.championPct} ${t('dades.opOnTimeWord')})`, 20, t('dades.termAvgDelayLabel', { val: f.championDelay }))}${box(415, 140, '#ef4444', t('dades.termSvgWorst'), f.worstStop, 18, `${f.worstLine} • ${t('dades.termAvgDelaySuffix', { val: f.worstDelay })}`)}${box(40, 260, '#f59e0b', t('dades.termSvgPeak'), f.peak, 20, t('dades.termPeakNetSuffix', { val: f.peakDelay }))}${box(415, 260, '#38bdf8', t('dades.termSvgGlobal'), `${f.punctuality} (${t('dades.termSvgSamples', { n: f.visits })})`, 20, t('dades.termSvgNetAvg', { val: f.netDelay }))}
  <text x="40" y="395" fill="#64748b" font-size="12">${esc(t('dades.termSvgFooter'))}</text>
</svg>`;
}

export function downloadSvg(f: Figures): void {
  const url = URL.createObjectURL(new Blob([scorecardSvg(f)], { type: 'image/svg+xml' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = `termometre-bus-mataro-${f.hours}h.svg`;
  a.click();
  URL.revokeObjectURL(url);
}
