'use strict';

/**
 * scripts/lib/html_scripts.js
 *
 * Shared HTML `<script defer>` parser and cross-page script-order validator
 * used by both scripts/minify_public.js and test/helpers/frontendLoader.cjs.
 * Uses only built-in Node.js modules.
 */

const LOCAL_DEFER_SCRIPT_RE = /^([ \t]*)<script\s+defer\s+src="(\/js\/[^"?#]+\.js)(\?[^"]*)?"\s*><\/script>[ \t]*(\r?\n)?/gm;

function parseLocalScripts(html) {
  const matches = [];
  for (const match of html.matchAll(LOCAL_DEFER_SCRIPT_RE)) {
    matches.push({
      fullMatch: match[0],
      indent: match[1] || '',
      urlPath: match[2],
      query: match[3] || '',
      newline: match[4] || ''
    });
  }
  return matches;
}

function parseLocalScriptPaths(html) {
  return parseLocalScripts(html).map((m) => `public${m.urlPath}`);
}

function assertConsistentOrder(pages, scriptList, chunkName) {
  if (scriptList.length <= 1) return;
  const targetSet = new Set(scriptList);
  for (const p of pages) {
    const pageOrder = p.matches.map((m) => m.urlPath).filter((u) => targetSet.has(u));
    if (pageOrder.length !== scriptList.length) continue;
    for (let i = 0; i < scriptList.length; i++) {
      if (pageOrder[i] !== scriptList[i]) {
        throw new Error(
          `inconsistent script order for ${chunkName} chunk in ${p.page}.html: ` +
          `expected ${scriptList[i]} at position ${i}, found ${pageOrder[i]}`
        );
      }
    }
  }
}

/**
 * Checks every pair of pages for consistent relative ordering of all scripts
 * shared between those two pages.
 *
 * @param {Array<{ page: string, scripts: string[] }>} pageEntries
 * @returns {string[]} List of human-readable order mismatch errors.
 */
function findSharedScriptOrderErrors(pageEntries) {
  const errors = [];
  for (let i = 0; i < pageEntries.length; i++) {
    const a = pageEntries[i];
    const setA = new Set(a.scripts);
    for (let j = i + 1; j < pageEntries.length; j++) {
      const b = pageEntries[j];
      const setB = new Set(b.scripts);
      const sharedInA = a.scripts.filter((s) => setB.has(s));
      if (sharedInA.length <= 1) continue;
      const sharedInB = b.scripts.filter((s) => setA.has(s));
      for (let k = 0; k < sharedInA.length; k++) {
        if (sharedInA[k] !== sharedInB[k]) {
          errors.push(
            `Cross-page shared script order mismatch between ${a.page} and ${b.page}: ` +
            `at shared position ${k}, ${a.page} loads ${sharedInA[k]} while ${b.page} loads ${sharedInB[k]}`
          );
          break;
        }
      }
    }
  }
  return errors;
}

module.exports = {
  LOCAL_DEFER_SCRIPT_RE,
  parseLocalScripts,
  parseLocalScriptPaths,
  assertConsistentOrder,
  findSharedScriptOrderErrors
};
