/**
 * ESLint flat config for Arribo!.
 *
 * Deliberately conservative: correctness rules that catch real defects
 * (unreachable code, duplicate keys, NaN comparisons) rather than style
 * churn. `npm run lint` runs with `--max-warnings 0` as a strict CI gate
 * alongside `npm run test:syntax`. The frontend has its own: web/eslint.config.js.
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
  { ignores: ['node_modules/**', 'data/**', 'web/**', 'public/**', 'dist/**', '.agents/**', 'prompts/**', '.direnv/**'] },

  // ESLint config, maintenance scripts, and tests (including .cjs helpers): CommonJS on Node.
  {
    files: ['eslint.config.js', 'scripts/**/*.js', 'test/**/*.js', 'test/**/*.cjs'],
    languageOptions: {
      ecmaVersion: 2023,
      sourceType: 'commonjs',
      globals: { ...globals.node }
    },
    rules: correctness
  }
];
