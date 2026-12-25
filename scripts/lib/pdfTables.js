'use strict';
/**
 * Timetables out of a PDF whose column heads are written at a slant.
 *
 * Reads what `mutool draw -F stext -o out.xml in.pdf` (MuPDF, a tool to have
 * installed, not part of Arribo) says: every letter with its place.
 */

const entity = { quot: '"', apos: "'", lt: '<', gt: '>', amp: '&' };
const plain = (s) => s.replace(/&#x([0-9a-f]+);/gi, (_, h) => String.fromCodePoint(parseInt(h, 16)))
  .replace(/&(quot|apos|lt|gt|amp);/g, (_, n) => entity[n]);

/** The slanted lines of a page, each at the foot of its column. */
function slanted(page) {
  const out = [];
  for (const m of page.matchAll(/<line bbox="([^"]+)" wmode="0" dir="([^"]+)" flags="0" text="([^"]*)">/g)) {
    const [x, , , y] = m[1].split(' ').map(Number), text = plain(m[3]).trim();
    if (text && Math.abs(Number(m[2].split(' ')[1])) > 0.1) out.push({ x, y, text });
  }
  return out;
}

/** The words written straight. A gap ends a word: the tables have no spaces. */
function words(page) {
  const out = [];
  for (const line of page.matchAll(/<line bbox="[^"]+" wmode="0" dir="1 0"[^>]*>([\s\S]*?)<\/line>/g)) {
    let word = null;
    for (const c of line[1].matchAll(/<char c="([^"]*)" quad="([^"]+)"[^>]*? y="([\d.]+)"/g)) {
      const [x0, , x1] = c[2].split(' ').map(Number), y = Number(c[3]), ch = plain(c[1]);
      if (!ch.trim()) word = null;
      else if (word && x0 - word.x1 < 1.5 && Math.abs(word.y - y) < 1) { word.text += ch; word.x1 = x1; }
      else out.push(word = { x0, x1, y, text: ch });
    }
  }
  return out;
}

/** Minutes of "7:05", or of the fraction of a day that a badly formatted cell shows ("0,291"). */
function minutes(text) {
  const clock = /^(\d{1,2}):(\d\d)$/.exec(text);
  if (clock) return Number(clock[1]) * 60 + Number(clock[2]);
  if (/^0,\d+$/.test(text)) return Math.round(Number(text.replace(',', '.')) * 1440);
  return null;
}

/**
 * Every table: `heads`, one per column; `rows`, each with a minute or null per
 * column and its `note`; and `side`, the letters written down the left edge.
 */
function pdfTables(xml) {
  const tables = [];
  xml.split('<page ').slice(1).forEach((page, n) => {
    const flat = words(page), bands = [];
    for (const h of slanted(page).sort((a, b) => a.y - b.y)) {
      const band = bands.find((b) => Math.abs(b.y - h.y) < 12);
      if (band) band.heads.push(h); else bands.push({ y: h.y, heads: [h] });
    }
    const pageSide = flat.filter((w) => /^[A-Z]$/.test(w.text) && w.x0 < 75).sort((a, b) => a.y - b.y).map((w) => w.text).join('');
    bands.forEach((band, i) => {
      const end = bands[i + 1] ? bands[i + 1].y - 60 : Infinity;
      let rows = [];
      for (const w of flat.filter((w) => w.y > band.y - 3 && w.y < end && /^(\d{1,2}:\d\d|[.…]+|0,\d+)$/.test(w.text))) {
        const row = rows.find((r) => Math.abs(r.y - w.y) < 3);
        if (row) row.cells.push(w); else rows.push({ y: w.y, cells: [w] });
      }
      rows = rows.filter((r) => r.cells.filter((c) => minutes(c.text) !== null).length > 2).sort((a, b) => a.y - b.y);
      const columns = [], middle = (w) => (w.x0 + w.x1) / 2;
      for (const w of rows.flatMap((r) => r.cells)) if (!columns.some((x) => Math.abs(x - middle(w)) < 8)) columns.push(middle(w));
      columns.sort((a, b) => a - b);
      const heads = band.heads.sort((a, b) => a.x - b.x).map((h) => h.text).filter((t) => t !== 'Nota');
      if (heads.length !== columns.length) throw new Error(`page ${n + 1}: ${heads.length} heads over ${columns.length} columns`);
      tables.push({
        page: n + 1, side: pageSide, heads,
        rows: rows.map((r) => ({
          at: columns.map((x) => { const cell = r.cells.find((w) => Math.abs(x - middle(w)) < 8); return cell ? minutes(cell.text) : null; }),
          note: flat.filter((w) => Math.abs(w.y - r.y) < 3 && w.x1 < columns[0] - 8 && w.x0 > 70).map((w) => w.text).join(''),
        })),
      });
    });
  });
  return tables;
}

module.exports = { pdfTables, minutes };
