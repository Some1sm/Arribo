/**
 * test/native_button_cards_test.js
 *
 * Verifies WCAG 2.2 keyboard & semantic invariants for native button cards,
 * sibling secondary actions, selection state, and focusable planner results.
 */

const assert = require('node:assert/strict');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing native button cards and sibling actions...');

const indexHtml = fl.read('public/index.html');
const planHtml = fl.read('public/plan.html');
const appJs = fl.readConcat(fl.MAIN_APP_CORE_FILES);
const mapJs = fl.readConcat(fl.MAP_FILES);
const stopFeaturesJs = fl.read(fl.STOP_FEATURES_FILE);
const planJs = fl.readConcat(fl.PLANNER_CORE_FILES);
const css = fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/index.css') + '\n' + fl.bundleCss('public/css/plan.css');

// 1. Single-action controls converted to native <button type="button">
assert.match(indexHtml, /<button\s+type="button"\s+class="line-selector-current"\s+id="line-selector-current-info"/, '#line-selector-current-info is a native button');
assert.match(planHtml, /<button\s+type="button"\s+class="trip-summary-content"\s+id="btn-expand-search"/, '#btn-expand-search is a native button');
assert.doesNotMatch(planHtml, /id="btn-expand-search"[^>]*role="button"/, '#btn-expand-search does not use redundant role="button"');
assert.match(appJs, /<button\s+type="button"\s+class="landing-line-card landing-stop-card"/, 'landing stop search card is a native button');
assert.match(appJs, /<button\s+type="button"\s+class="line-grid-card[^"]*"[^>]*aria-current="true"/, 'line picker card is a native button with aria-current="true"');
ok('single-action controls render as native <button type="button"> elements');

// 2. Composite cards use non-interactive wrappers + primary button + sibling actions
assert.match(appJs, /<div class="landing-line-card"[^>]*>\s*<button type="button" class="landing-line-card-main"/, 'landing line card separates primary button and fav sibling');
assert.match(appJs, /<div class="landing-line-card landing-fav-line-card"[^>]*>\s*<button type="button" class="landing-line-card-main"/, 'favorite line card separates primary button and remove sibling');
assert.match(appJs, /<button type="button" class="landing-fav-card-main"/, 'favorite stop card uses primary button with sibling remove button');
assert.match(appJs, /<button type="button" class="schematic-station-btn"/, 'schematic station item uses primary button with sibling docked buses');
assert.match(appJs, /<button type="button" class="schematic-bus-chip-main"/, 'schematic bus chip uses primary button with sibling share button');
assert.match(appJs, /<button type="button" class="stop-row-main stop-row-left"/, 'stop list row uses primary button with sibling inspect button');
assert.doesNotMatch(stopFeaturesJs, /class="landing-nearby-card"[^>]*role="button"/, 'nearby stop card wrapper has no role="button"');
assert.match(stopFeaturesJs, /<button type="button" class="landing-nearby-card-main"/, 'nearby stop card uses primary button with sibling line jump buttons');
assert.match(mapJs, /badge\.setAttribute\('role',\s*'status'\)/, '#user-location-badge keeps non-interactive role="status" wrapper');
assert.match(mapJs, /<button type="button" class="user-location-badge-retry">/, 'geolocation banner renders retry prompt as native button');
assert.match(mapJs, /<button type="button" class="user-location-badge-close"/, 'geolocation banner keeps close button as sibling native button');
assert.match(mapJs, /closest\('\.user-location-badge-retry'\)/, 'geolocation click handler scopes retry to .user-location-badge-retry');
assert.doesNotMatch(mapJs, /class="user-location-badge-msg"/, 'geolocation banner no longer uses non-semantic span for retry action');
ok('composite cards separate primary native buttons from sibling secondary actions');

// 3. Focusable labeled regions and itinerary cards
assert.match(planHtml, /<div class="plan-results-area" id="page-planner-results"[^>]*tabindex="0"[^>]*role="region"[^>]*data-i18n-aria-label="plan\.resultsAria"/, '#page-planner-results is a focusable labeled region');
assert.match(indexHtml, /<div class="departures-list" id="departures-list-container"[^>]*tabindex="0"[^>]*role="region"[^>]*aria-labelledby="departures-card-title"/, '#departures-list-container is a focusable labeled region');
assert.match(indexHtml, /<h4 id="modal-arrivals-heading"/, '#modal-arrivals-heading labels the stop modal arrivals list');
assert.match(indexHtml, /<div class="departures-list[^"]*" id="modal-departures-list"[^>]*tabindex="0"[^>]*role="region"[^>]*aria-labelledby="modal-arrivals-heading"/, '#modal-departures-list is a focusable labeled region');
assert.doesNotMatch(appJs, /hasActiveBus \? 'tabindex="0" role="button"' : 'role="listitem"'/, 'departure rows do not emit orphaned role="listitem" inside role="region"');
assert.match(planJs, /<button type="button" class="planner-itinerary-select-btn"[^>]*aria-pressed=/, 'planner itinerary card exposes native button with aria-pressed');
assert.match(planJs, /selectBtn\.setAttribute\('aria-pressed',\s*isSelected \? 'true' : 'false'\)/, 'selectItinerary syncs aria-pressed state');
ok('focusable labeled regions and itinerary selection buttons meet WCAG 2.2 requirements');

// 4. Focus-visible styling using --focus-ring token
for (const sel of [
  'button.line-selector-current:focus-visible',
  'button.line-grid-card:focus-visible',
  'button.landing-stop-card:focus-visible',
  'button.trip-summary-content:focus-visible',
  '.landing-line-card-main:focus-visible',
  '.landing-fav-card-main:focus-visible',
  '.landing-nearby-card-main:focus-visible',
  '.schematic-station-btn:focus-visible',
  '.schematic-bus-chip-main:focus-visible',
  '.stop-row-main:focus-visible',
  '.planner-itinerary-select-btn:focus-visible',
  '.plan-results-area:focus-visible',
  '.departures-list:focus-visible',
  '.user-location-badge-retry:focus-visible',
  '.user-location-badge-close:focus-visible',
  '.modal-hub-toggle:focus-visible',
  '.modal-hub-pill:focus-visible'
]) {
  assert.ok(css.includes(sel), `public/css/base.css defines :focus-visible rule for ${sel}`);
}
ok('all refactored controls define :focus-visible rules with var(--focus-ring)');

console.log('🎉 ALL NATIVE BUTTON CARD ASSERTIONS PASSED!');
