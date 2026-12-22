import globals from 'globals';
import solid from 'eslint-plugin-solid/configs/v2';
import tseslint from 'typescript-eslint';

/** Rules that are effectively always bugs and carry no style opinion (as in the root config). */
const correctness = {
  'no-const-assign': 'error',
  'no-dupe-args': 'error',
  'no-dupe-keys': 'error',
  'no-dupe-class-members': 'error',
  'no-self-assign': 'error',
  'no-cond-assign': ['error', 'except-parens'],
  'no-unreachable': 'error',
  'no-func-assign': 'error',
  'no-obj-calls': 'error',
  'no-sparse-arrays': 'error',
  'no-unsafe-negation': 'error',
  'use-isnan': 'error',
  'valid-typeof': 'error',
  'no-fallthrough': 'error',
  '@typescript-eslint/no-unused-vars': ['warn', { args: 'none', varsIgnorePattern: '^_' }],
  '@typescript-eslint/no-explicit-any': 'error',
  '@typescript-eslint/consistent-type-imports': 'error',
};

export default tseslint.config(
  { ignores: ['dist/**', 'dist-sw/**', 'node_modules/**'] },
  {
    files: ['**/*.{ts,tsx}'],
    languageOptions: { parser: tseslint.parser, globals: { ...globals.browser } },
    plugins: { '@typescript-eslint': tseslint.plugin },
    rules: correctness,
  },
  {
    ...solid,
    files: ['src/**/*.tsx', 'test/**/*.tsx'],
    // held(accessor) reads it in a memo.
    rules: { ...solid.rules, 'solid/reactivity': ['warn', { customReactiveFunctions: ['held'] }] },
  },
  {
    files: ['scripts/**/*.mjs'],
    languageOptions: { ecmaVersion: 2023, sourceType: 'module', globals: { ...globals.node } },
    rules: { 'no-undef': 'error', 'no-unused-vars': 'error', 'no-unreachable': 'error' },
  },
  // Leaflet lives in src/map/ only.
  {
    files: ['src/**/*.{ts,tsx}'],
    ignores: ['src/map/**'],
    rules: {
      'no-restricted-imports': ['error', {
        paths: [{ name: 'leaflet', message: 'Only src/map/ imports Leaflet; use its typed interface.' }],
      }],
    },
  },
  // Page code goes through shared/api: timeouts, aborts, dedupe and stale guards live there.
  {
    files: ['src/pages/**/*.{ts,tsx}'],
    rules: {
      'no-restricted-globals': ['error', { name: 'fetch', message: 'Use shared/api (api, LatestRequest).' }],
      'no-restricted-syntax': ['error', {
        selector: 'NewExpression[callee.name="AbortController"]',
        message: 'Use LatestRequest from shared/api instead of a manual AbortController.',
      }],
    },
  },
);
