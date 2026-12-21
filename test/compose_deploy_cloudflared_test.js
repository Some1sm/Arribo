'use strict';

const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');
const COMPOSE_PATH = path.join(ROOT, 'compose.yaml');
const DOCKERFILE_PATH = path.join(ROOT, 'Dockerfile');
const DEPLOY_PATH = path.join(ROOT, '.forgejo', 'workflows', 'deploy.yaml');

const composeText = fs.readFileSync(COMPOSE_PATH, 'utf8');
const dockerfileText = fs.readFileSync(DOCKERFILE_PATH, 'utf8');
const deployText = fs.readFileSync(DEPLOY_PATH, 'utf8');

function extractServiceBlock(yamlText, serviceName) {
  const lines = yamlText.split(/\r?\n/);
  const header = `  ${serviceName}:`;
  const startIdx = lines.findIndex((line) => line === header);
  assert.notEqual(startIdx, -1, `service '${serviceName}' must exist in compose.yaml`);

  const blockLines = [];
  for (let i = startIdx + 1; i < lines.length; i++) {
    const line = lines[i];
    if (line !== '' && !line.startsWith('    ')) {
      break;
    }
    blockLines.push(line);
  }
  return blockLines.join('\n');
}

function extractWaitStepScript(workflowText) {
  const stepHeader = '      - name: Wait for the container to be healthy';
  const startIdx = workflowText.indexOf(stepHeader);
  assert.notEqual(startIdx, -1, 'Wait for the container to be healthy step must exist in deploy.yaml');

  const afterHeader = workflowText.slice(startIdx);
  const runMatch = afterHeader.match(/\n        run: \|\r?\n([\s\S]*)$/);
  assert.ok(runMatch, 'Wait step must contain a run: | block');

  const lines = runMatch[1].split(/\r?\n/);
  const scriptLines = [];
  for (const line of lines) {
    if (line === '') {
      scriptLines.push('');
      continue;
    }
    if (!line.startsWith('          ')) {
      break;
    }
    scriptLines.push(line.slice(10));
  }
  return scriptLines.join('\n').trimEnd() + '\n';
}

// 1. compose.yaml and Dockerfile contract checks
{
  const arriboBlock = extractServiceBlock(composeText, 'arribo');
  const cloudflaredBlock = extractServiceBlock(composeText, 'cloudflared');

  assert.match(
    arriboBlock,
    /tmpfs:\s*\r?\n\s+-\s*\/tmp:size=64m,noexec,nosuid,nodev\b/,
    'arribo must mount /tmp tmpfs with size=64m,noexec,nosuid,nodev'
  );
  assert.match(
    arriboBlock,
    /healthcheck:[\s\S]*?\r?\n\s+start_interval:\s*3s\b/,
    'arribo healthcheck must define start_interval: 3s to match Dockerfile'
  );
  assert.match(
    arriboBlock,
    /stop_grace_period:\s*15s\b/,
    'arribo must keep stop_grace_period: 15s'
  );
  assert.match(
    arriboBlock,
    /ulimits:\s*\r?\n\s+core:\s*\r?\n\s+soft:\s*0\s*\r?\n\s+hard:\s*0\b/,
    'arribo must keep ulimits.core soft/hard set to 0'
  );

  assert.match(
    cloudflaredBlock,
    /TUNNEL_TOKEN=\$\{CLOUDFLARE_TUNNEL_TOKEN:\?[^}]+\}/,
    'cloudflared must require CLOUDFLARE_TUNNEL_TOKEN using :? interpolation'
  );
  assert.doesNotMatch(
    cloudflaredBlock,
    /TUNNEL_TOKEN=\$\{CLOUDFLARE_TUNNEL_TOKEN:-\}/,
    'cloudflared must not default CLOUDFLARE_TUNNEL_TOKEN to empty'
  );
  assert.match(
    cloudflaredBlock,
    /depends_on:\s*\r?\n\s+arribo:\s*\r?\n\s+condition:\s*service_healthy/,
    'cloudflared must depend on arribo with condition: service_healthy'
  );

  // Preserve container hardening and memory limits; do not add an in-container healthcheck
  assert.match(cloudflaredBlock, /stop_grace_period:\s*15s\b/, 'cloudflared must define stop_grace_period: 15s');
  assert.match(
    cloudflaredBlock,
    /ulimits:\s*\r?\n\s+core:\s*\r?\n\s+soft:\s*0\s*\r?\n\s+hard:\s*0\b/,
    'cloudflared must define ulimits.core soft/hard set to 0'
  );
  assert.match(cloudflaredBlock, /cap_drop:\s*\r?\n\s+-\s*ALL/, 'cloudflared must keep cap_drop: [ALL]');
  assert.match(cloudflaredBlock, /no-new-privileges:true/, 'cloudflared must keep no-new-privileges:true');
  assert.match(cloudflaredBlock, /read_only:\s*true/, 'cloudflared must keep read_only: true');
  assert.match(cloudflaredBlock, /memory:\s*128M/, 'cloudflared must keep 128M memory limit');
  assert.match(cloudflaredBlock, /memory:\s*32M/, 'cloudflared must keep 32M memory reservation');
  assert.doesNotMatch(cloudflaredBlock, /^\s+healthcheck:/m, 'cloudflared must not define an in-container healthcheck');

  // Dockerfile build reproducibility and script-free install checks
  assert.match(
    dockerfileText,
    /^RUN\s+[^\r\n]*\bnpm ci\b[^\r\n]*--ignore-scripts\b/m,
    'Dockerfile must run npm ci with --ignore-scripts'
  );
  assert.match(
    dockerfileText,
    /^\s+CGO_ENABLED=0\s+go build\b[^\r\n]*-buildvcs=false\b/m,
    'Dockerfile must run go build with -buildvcs=false'
  );
  assert.match(
    dockerfileText,
    /^HEALTHCHECK\b[^\r\n]*--start-interval=3s\b/m,
    'Dockerfile HEALTHCHECK must define --start-interval=3s'
  );
}

// 2. .forgejo/workflows/deploy.yaml static contract checks
const waitScript = extractWaitStepScript(deployText);
{
  const arriboIdx = waitScript.indexOf('arribo');
  const cfIdx = waitScript.indexOf('arribo-cloudflared');
  assert.ok(arriboIdx !== -1 && cfIdx !== -1 && arriboIdx < cfIdx, 'deploy check must verify arribo before arribo-cloudflared');

  assert.ok(waitScript.includes('{{.State.Health.Status}}'), 'deploy check must inspect arribo health status');
  assert.ok(waitScript.includes('{{.State.Status}}'), 'deploy check must inspect arribo-cloudflared .State.Status');
  assert.ok(waitScript.includes('{{.State.Running}}'), 'deploy check must inspect arribo-cloudflared .State.Running');
  assert.ok(waitScript.includes('{{.State.Restarting}}'), 'deploy check must inspect arribo-cloudflared .State.Restarting');
  assert.ok(waitScript.includes('{{.RestartCount}}'), 'deploy check must inspect arribo-cloudflared .RestartCount');
  assert.ok(
    waitScript.includes('docker logs --tail 50 arribo-cloudflared 2>&1'),
    'deploy check must print last 50 lines of arribo-cloudflared logs on failure'
  );

  const sleepMatch = waitScript.match(/sleep\s+(1[0-5])\b/);
  assert.ok(sleepMatch, 'deploy check must wait a 10 to 15 second stabilization window');
}

// 3. docker compose config checks (when docker compose is available)
{
  const dcVersion = spawnSync('docker', ['compose', 'version'], { encoding: 'utf8' });
  if (dcVersion.status === 0) {
    const envWithoutToken = { ...process.env };
    delete envWithoutToken.CLOUDFLARE_TUNNEL_TOKEN;

    const unsetRes = spawnSync('docker', ['compose', 'config'], {
      cwd: ROOT,
      encoding: 'utf8',
      env: envWithoutToken
    });
    assert.notEqual(unsetRes.status, 0, 'docker compose config must fail when CLOUDFLARE_TUNNEL_TOKEN is unset');
    assert.match(
      unsetRes.stdout + unsetRes.stderr,
      /CLOUDFLARE_TUNNEL_TOKEN is required/,
      'docker compose config error must mention CLOUDFLARE_TUNNEL_TOKEN is required'
    );

    const emptyRes = spawnSync('docker', ['compose', 'config'], {
      cwd: ROOT,
      encoding: 'utf8',
      env: { ...envWithoutToken, CLOUDFLARE_TUNNEL_TOKEN: '' }
    });
    assert.notEqual(emptyRes.status, 0, 'docker compose config must fail when CLOUDFLARE_TUNNEL_TOKEN is empty');

    const validRes = spawnSync('docker', ['compose', 'config'], {
      cwd: ROOT,
      encoding: 'utf8',
      env: { ...envWithoutToken, CLOUDFLARE_TUNNEL_TOKEN: 'test-tunnel-token' }
    });
    assert.equal(validRes.status, 0, `docker compose config must succeed with token: ${validRes.stderr}`);
    assert.match(validRes.stdout, /condition:\s*service_healthy/, 'rendered compose config must include service_healthy');

    const renderedArribo = extractServiceBlock(validRes.stdout, 'arribo');
    const renderedCloudflared = extractServiceBlock(validRes.stdout, 'cloudflared');
    assert.match(renderedArribo, /start_interval:\s*3s\b/, 'rendered arribo config must include start_interval: 3s');
    assert.match(
      renderedArribo,
      /\/tmp:size=64m,noexec,nosuid,nodev\b/,
      'rendered arribo config must include hardened /tmp tmpfs options'
    );
    assert.match(
      renderedCloudflared,
      /stop_grace_period:\s*15s\b/,
      'rendered cloudflared config must include stop_grace_period: 15s'
    );
    assert.match(
      renderedCloudflared,
      /ulimits:\s*\r?\n\s+core:\s*\r?\n\s+soft:\s*0\s*\r?\n\s+hard:\s*0\b/,
      'rendered cloudflared config must include ulimits.core soft/hard 0'
    );
  }
}

// 4. Behavioral checks on the deploy.yaml health-check shell script (POSIX sh)
if (process.platform !== 'win32') {
  function runWaitScriptScenario(dockerScriptBody) {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-deploy-check-'));
    try {
      const binDir = path.join(tmpDir, 'bin');
      fs.mkdirSync(binDir, { recursive: true });

      const fakeDocker = path.join(binDir, 'docker');
      fs.writeFileSync(fakeDocker, '#!/bin/sh\n' + dockerScriptBody + '\n', { mode: 0o755 });

      const fakeSleep = path.join(binDir, 'sleep');
      fs.writeFileSync(fakeSleep, '#!/bin/sh\nexit 0\n', { mode: 0o755 });

      const scriptPath = path.join(tmpDir, 'wait.sh');
      fs.writeFileSync(scriptPath, waitScript, { mode: 0o755 });

      return spawnSync('sh', [scriptPath], {
        cwd: tmpDir,
        encoding: 'utf8',
        env: {
          ...process.env,
          PATH: `${binDir}:${process.env.PATH || ''}`,
          STATE_DIR: tmpDir
        }
      });
    } finally {
      fs.rmSync(tmpDir, { recursive: true, force: true });
    }
  }

  // 4a. Happy path: arribo healthy, cloudflared starts after one poll and stays stable
  {
    const res = runWaitScriptScenario(`
      if [ "$1" = "inspect" ]; then
        case "$*" in
          *" arribo-cloudflared"*)
            count_file="$STATE_DIR/cf_count"
            n=$(cat "$count_file" 2>/dev/null || echo 0)
            n=$((n + 1))
            echo "$n" > "$count_file"
            if [ "$n" -eq 1 ]; then
              echo "created false false 0"
            else
              echo "running true false 0"
            fi
            exit 0
            ;;
          *" arribo"*)
            echo "healthy"
            exit 0
            ;;
        esac
      fi
      exit 1
    `);
    assert.equal(res.status, 0, `happy path should exit 0, got ${res.status}:\n${res.stdout}\n${res.stderr}`);
    assert.match(res.stdout, /arribo is healthy/);
    assert.match(res.stdout, /arribo-cloudflared is running stably/);
  }

  // 4b. Missing arribo-cloudflared fails with diagnostics and rollback hint
  {
    const res = runWaitScriptScenario(`
      if [ "$1" = "inspect" ]; then
        case "$*" in
          *" arribo-cloudflared"*)
            echo "Error: No such object: arribo-cloudflared" >&2
            exit 1
            ;;
          *" arribo"*)
            echo "healthy"
            exit 0
            ;;
        esac
      fi
      if [ "$1" = "logs" ]; then
        echo "Error: No such container: arribo-cloudflared" >&2
        exit 1
      fi
      exit 1
    `);
    assert.notEqual(res.status, 0, 'missing arribo-cloudflared must exit non-zero');
    const out = res.stdout + res.stderr;
    assert.match(out, /status=missing/);
    assert.match(out, /Roll back:/);
  }

  // 4c. RestartCount increment during stabilization window fails with logs and rollback hint
  {
    const res = runWaitScriptScenario(`
      if [ "$1" = "inspect" ]; then
        case "$*" in
          *" arribo-cloudflared"*)
            count_file="$STATE_DIR/cf_count"
            n=$(cat "$count_file" 2>/dev/null || echo 0)
            n=$((n + 1))
            echo "$n" > "$count_file"
            if [ "$n" -eq 1 ]; then
              echo "running true false 0"
            else
              echo "running true false 1"
            fi
            exit 0
            ;;
          *" arribo"*)
            echo "healthy"
            exit 0
            ;;
        esac
      fi
      if [ "$1" = "logs" ]; then
        echo "ERR Invalid tunnel token"
        exit 0
      fi
      exit 1
    `);
    assert.notEqual(res.status, 0, 'incremented RestartCount must exit non-zero');
    const out = res.stdout + res.stderr;
    assert.match(out, /restarts=1/);
    assert.match(out, /ERR Invalid tunnel token/);
    assert.match(out, /Roll back:/);
  }

  // 4d. Restarting=true during stabilization window fails with logs and rollback hint
  {
    const res = runWaitScriptScenario(`
      if [ "$1" = "inspect" ]; then
        case "$*" in
          *" arribo-cloudflared"*)
            count_file="$STATE_DIR/cf_count"
            n=$(cat "$count_file" 2>/dev/null || echo 0)
            n=$((n + 1))
            echo "$n" > "$count_file"
            if [ "$n" -eq 1 ]; then
              echo "running true false 0"
            else
              echo "restarting true true 0"
            fi
            exit 0
            ;;
          *" arribo"*)
            echo "healthy"
            exit 0
            ;;
        esac
      fi
      if [ "$1" = "logs" ]; then
        echo "ERR Tunnel disconnected"
        exit 0
      fi
      exit 1
    `);
    assert.notEqual(res.status, 0, 'restarting=true during stabilization must exit non-zero');
    const out = res.stdout + res.stderr;
    assert.match(out, /restarting=true/);
    assert.match(out, /ERR Tunnel disconnected/);
    assert.match(out, /Roll back:/);
  }
}

console.log('compose_deploy_cloudflared_test: all checks passed.');
