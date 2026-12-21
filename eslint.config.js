/**
 * ESLint flat config for Arribo!.
 *
 * Deliberately conservative: correctness rules that catch real defects
 * (unreachable code, duplicate keys, NaN comparisons) rather than style
 * churn. `npm run lint` runs with `--max-warnings 0` as a strict CI gate
 * alongside `npm run test:syntax`.
 */
const globals = require('globals');

/** Rules that are effectively always bugs and carry no style opinion. */
const correctness = {
  'no-const-assign': 'error',
  'no-dupe-args': 'error',
  'no-dupe-keys': 'error',
  'no-dupe-class-members': 'error',
  'no-self-assign': 'error',
  'no-cond-assign': ['error', 'except-parens'],
  'no-unreachable': 'error',
  'no-func-assign': 'error',
  'no-import-assign': 'error',
  'no-obj-calls': 'error',
  'no-sparse-arrays': 'error',
  'no-unsafe-negation': 'error',
  'use-isnan': 'error',
  'valid-typeof': 'error',
  'no-fallthrough': 'error',
  'no-undef': 'error',
  'no-unused-vars': ['warn', { args: 'none', varsIgnorePattern: '^_' }]
};

module.exports = [
  { ignores: ['node_modules/**', 'data/**', '.agents/**', 'prompts/**', '.direnv/**'] },

  // Service worker: classic script with ServiceWorker globals.
  {
    files: ['public/sw.js'],
    languageOptions: {
      ecmaVersion: 2023,
      sourceType: 'script',
      globals: { ...globals.serviceworker }
    },
    rules: correctness
  },

  // ESLint config, maintenance scripts, and tests (including .cjs helpers): CommonJS on Node.
  {
    files: ['eslint.config.js', 'scripts/**/*.js', 'test/**/*.js', 'test/**/*.cjs'],
    languageOptions: {
      ecmaVersion: 2023,
      sourceType: 'commonjs',
      globals: { ...globals.node }
    },
    rules: correctness
  },

  // Browser bundle: classic scripts, no module syntax, relies on DOM globals.
  {
    files: ['public/js/**/*.js'],
    languageOptions: {
      ecmaVersion: 2023,
      sourceType: 'script',
      globals: {
        ...globals.browser,
        // Leaflet is loaded as a classic script from unpkg and sets window.L.
        // public/js/features/map/map-core.js guards on `typeof L === 'undefined'` before first use.
        L: 'readonly',
        // Cross-file globals in the classic-script bundle. These are NOT
        // properties of `window`; they resolve through the shared global
        // lexical scope, which means they only work while the HTML script
        // order is preserved (public/js/features/map/map-core.js defines
        // TransitMap and exposes it on window).
        TransitMap: 'readonly',
        // public/js/features/map/map-helpers.js defines these;
        // public/js/features/map/network-core.js subclasses TransitMap and
        // reuses its snapping helper and bus/train icon markup rather than forking
        // them, so it reads them from the same shared lexical scope.
        snapStopToPolyline: 'readonly',
        CANONICAL_BUS_ICON_INNER_SVG: 'readonly',
        TRAIN_ICON_INNER_SVG: 'readonly'
      }
    },
    rules: correctness
  },

  // Screen and feature modules must use window.TransitRequest (public/js/shared/requests.js)
  // instead of raw fetch() or manual AbortController allocation, and window.TransitStore /
  // window.TransitUtils instead of direct localStorage access.
  {
    files: ['public/js/screens/**/*.js', 'public/js/features/**/*.js'],
    rules: {
      'no-restricted-syntax': [
        'error',
        {
          selector: 'CallExpression[callee.name="fetch"]',
          message: 'Use window.TransitRequest instead of raw fetch() in screen/feature modules.'
        },
        {
          selector: 'CallExpression[callee.type="MemberExpression"][callee.property.name="fetch"][callee.object.name=/^(window|globalThis|self)$/]',
          message: 'Use window.TransitRequest instead of raw fetch() in screen/feature modules.'
        },
        {
          selector: 'NewExpression[callee.name="AbortController"]',
          message: 'Use window.TransitRequest instead of manual new AbortController() in screen/feature modules.'
        },
        {
          selector: 'NewExpression[callee.type="MemberExpression"][callee.property.name="AbortController"][callee.object.name=/^(window|globalThis|self)$/]',
          message: 'Use window.TransitRequest instead of manual new AbortController() in screen/feature modules.'
        },
        {
          selector: 'MemberExpression[object.name="localStorage"]',
          message: 'Use window.TransitStore or window.TransitUtils instead of direct localStorage access in screen/feature modules.'
        },
        {
          selector: 'MemberExpression[property.name="localStorage"][object.name=/^(window|globalThis|self)$/]',
          message: 'Use window.TransitStore or window.TransitUtils instead of direct localStorage access in screen/feature modules.'
        }
      ]
    }
  }
];
