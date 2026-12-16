/**
 * vercel_proxy_config_test.js
 *
 * Static configuration regression tests ensuring:
 * 1. Every rewrite destination in vercel.json uses HTTPS with a non-IP
 *    fully-qualified hostname (never cleartext HTTP or a raw IP address).
 * 2. The catch-all /(.*) rewrite and .vercel-proxy output directory stay intact.
 * 3. compose.yaml binds port 3000 to loopback (127.0.0.1:3000:3000) rather than
 *    exposing cleartext HTTP on all host interfaces.
 */

'use strict';

const fs = require('node:fs');
const net = require('node:net');
const path = require('node:path');

const REPO = path.join(__dirname, '..');

let passed = 0;
const failed = [];

function check(cond, msg) {
  if (cond) {
    passed++;
    return;
  }
  failed.push(msg);
}

/**
 * Validates a Vercel rewrite destination URL.
 * Returns null when valid, or an error reason string when invalid.
 */
function validateRewriteDestination(destination) {
  if (typeof destination !== 'string' || destination.trim() === '') {
    return 'destination must be a non-empty string';
  }
  let parsed;
  try {
    parsed = new URL(destination);
  } catch {
    return `destination is not a valid URL: ${destination}`;
  }
  if (parsed.protocol !== 'https:') {
    return `destination must use https:// (got ${parsed.protocol}): ${destination}`;
  }
  const host = parsed.hostname;
  if (!host) {
    return `destination must include a hostname: ${destination}`;
  }
  const bareHost = host.startsWith('[') && host.endsWith(']') ? host.slice(1, -1) : host;
  if (net.isIP(bareHost) !== 0) {
    return `destination must use a DNS hostname, not an IP address (${bareHost}): ${destination}`;
  }
  if (bareHost.toLowerCase() === 'localhost' || !bareHost.includes('.')) {
    return `destination must use a fully-qualified hostname (${bareHost}): ${destination}`;
  }
  return null;
}

console.log('--- Vercel Proxy & VPS Origin Config Tests ---\n');

// 1. Validate vercel.json
{
  const vercelPath = path.join(REPO, 'vercel.json');
  const raw = fs.readFileSync(vercelPath, 'utf8');
  let config;
  try {
    config = JSON.parse(raw);
  } catch (err) {
    check(false, `vercel.json must be valid JSON: ${err.message}`);
  }

  if (config) {
    check(config.outputDirectory === '.vercel-proxy',
      `vercel.json outputDirectory must remain ".vercel-proxy" (got ${JSON.stringify(config.outputDirectory)})`);
    check(Array.isArray(config.rewrites) && config.rewrites.length > 0,
      'vercel.json must define a non-empty rewrites array');

    if (Array.isArray(config.rewrites)) {
      const hasCatchAll = config.rewrites.some((r) => r && r.source === '/(.*)');
      check(hasCatchAll, 'vercel.json must preserve the catch-all "/(.*)" rewrite source');

      config.rewrites.forEach((rule, idx) => {
        const err = validateRewriteDestination(rule && rule.destination);
        check(err === null, `vercel.json rewrites[${idx}].destination invalid: ${err}`);
      });
    }
  }
  console.log('  ✓ Test 1: vercel.json uses HTTPS with a non-IP hostname and preserves proxy structure');
}

// 2. Verify validator rejects insecure/regression inputs (fail-closed check)
{
  const badDestinations = [
    'http://87.106.33.66:3000/$1',
    'https://87.106.33.66/$1',
    'https://87.106.33.66:3000/$1',
    'https://[::1]/$1',
    'https://[2001:db8::1]/$1',
    'http://origin.arribo.example/$1',
    'https://localhost/$1',
    'https://arribo/$1',
    'not-a-url',
    ''
  ];
  for (const bad of badDestinations) {
    const err = validateRewriteDestination(bad);
    check(err !== null, `validator must reject insecure destination: ${JSON.stringify(bad)}`);
  }

  const goodDestinations = [
    'https://origin.arribo.example/$1',
    'https://origin.example.com/$1'
  ];
  for (const good of goodDestinations) {
    const err = validateRewriteDestination(good);
    check(err === null, `validator must accept valid HTTPS hostname destination ${good} (got ${err})`);
  }
  console.log('  ✓ Test 2: destination validator rejects HTTP, raw IPv4/IPv6, localhost, and malformed URLs');
}

// 3. Verify compose.yaml binds port 3000 to loopback only
{
  const composePath = path.join(REPO, 'compose.yaml');
  const lines = fs.readFileSync(composePath, 'utf8').split(/\r?\n/);
  const portMappings = [];
  let inPortsBlock = false;
  let portsIndent = -1;

  for (const rawLine of lines) {
    const line = rawLine.replace(/#.*$/, '');
    if (!line.trim()) continue;
    const indent = line.search(/\S/);
    const trimmed = line.trim();

    if (inPortsBlock) {
      if (indent > portsIndent && trimmed.startsWith('-')) {
        portMappings.push(trimmed);
        continue;
      }
      if (indent <= portsIndent) {
        inPortsBlock = false;
      }
    }
    if (trimmed === 'ports:') {
      inPortsBlock = true;
      portsIndent = indent;
    }
  }

  check(portMappings.length > 0, 'compose.yaml must declare a port mapping under ports:');
  for (const mapping of portMappings) {
    check(/127\.0\.0\.1:3000:3000/.test(mapping),
      `compose.yaml must bind port 3000 to loopback 127.0.0.1 only (found: ${mapping})`);
    check(!/^-\s*["']?(?:0\.0\.0\.0:)?3000:3000["']?$/.test(mapping),
      `compose.yaml must not expose cleartext port 3000 on all interfaces (found: ${mapping})`);
  }
  console.log('  ✓ Test 3: compose.yaml binds port 3000 to loopback (127.0.0.1) only');
}

console.log(`\nPassed: ${passed}, Failed: ${failed.length}`);
if (failed.length) {
  console.error('\nFAILURES:');
  failed.forEach((f, i) => console.error(`  ${i + 1}. ${f}`));
  process.exit(1);
}
console.log('ALL VERCEL PROXY CONFIG TESTS PASSED!');
