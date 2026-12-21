'use strict';

const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');
const COMPOSE_PATH = path.join(ROOT, 'compose.yaml');
const DEPLOY_PATH = path.join(ROOT, '.forgejo', 'workflows', 'deploy.yaml');

const composeText = fs.readFileSync(COMPOSE_PATH, 'utf8');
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

function extractWorkflowStepScript(workflowText, stepName) {
  const stepHeader = `      - name: ${stepName}`;
  const startIdx = workflowText.indexOf(stepHeader);
  assert.notEqual(startIdx, -1, `${stepName} step must exist in deploy.yaml`);

  const afterHeader = workflowText.slice(startIdx);
  const runMatch = afterHeader.match(/\n        run: \|\r?\n([\s\S]*)$/);
  assert.ok(runMatch, `${stepName} step must contain a run: | block`);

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

// 1. compose.yaml contract checks
{
  const cloudflaredBlock = extractServiceBlock(composeText, 'cloudflared');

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
  assert.match(cloudflaredBlock, /cap_drop:\s*\r?\n\s+-\s*ALL/, 'cloudflared must keep cap_drop: [ALL]');
  assert.match(cloudflaredBlock, /no-new-privileges:true/, 'cloudflared must keep no-new-privileges:true');
  assert.match(cloudflaredBlock, /read_only:\s*true/, 'cloudflared must keep read_only: true');
  assert.match(cloudflaredBlock, /memory:\s*128M/, 'cloudflared must keep 128M memory limit');
  assert.match(cloudflaredBlock, /memory:\s*32M/, 'cloudflared must keep 32M memory reservation');
  assert.doesNotMatch(cloudflaredBlock, /^\s+healthcheck:/m, 'cloudflared must not define an in-container healthcheck');
}

// 2. .forgejo/workflows/deploy.yaml static contract checks
const rollbackScript = extractWorkflowStepScript(deployText, 'Keep the running image for rollback');
const waitScript = extractWorkflowStepScript(deployText, 'Wait for the container to be healthy');
{
  assert.ok(rollbackScript.includes('{{.State.Status}}'), 'rollback step must inspect arribo .State.Status');
  assert.ok(rollbackScript.includes('{{.State.Health.Status}}'), 'rollback step must inspect arribo .State.Health.Status');
  assert.ok(rollbackScript.includes('{{.Image}}'), 'rollback step must inspect arribo .Image');
  assert.ok(!rollbackScript.includes('docker tag arribo-arribo:latest arribo-arribo:previous'), 'rollback step must tag inspected container image ID, not :latest blindly');

  const arriboIdx = waitScript.indexOf('arribo');
  const cfIdx = waitScript.indexOf('arribo-cloudflared');
  assert.ok(arriboIdx !== -1 && cfIdx !== -1 && arriboIdx < cfIdx, 'deploy check must verify arribo before arribo-cloudflared');

  assert.ok(waitScript.includes("docker image inspect -f '{{.Id}}' arribo-arribo:latest"), 'deploy check must resolve expected arribo-arribo:latest image ID');
  assert.ok(waitScript.includes('{{.Image}}'), 'deploy check must inspect arribo .Image');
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
  }
}

// 4. Behavioral checks on the deploy.yaml shell scripts (POSIX sh)
if (process.platform !== 'win32') {
  function runScriptScenario(scriptContent, dockerScriptBody) {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-deploy-check-'));
    try {
      const binDir = path.join(tmpDir, 'bin');
      fs.mkdirSync(binDir, { recursive: true });

      const fakeDocker = path.join(binDir, 'docker');
      fs.writeFileSync(fakeDocker, '#!/bin/sh\n' + dockerScriptBody + '\n', { mode: 0o755 });

      const fakeSleep = path.join(binDir, 'sleep');
      fs.writeFileSync(fakeSleep, '#!/bin/sh\nexit 0\n', { mode: 0o755 });

      const scriptPath = path.join(tmpDir, 'step.sh');
      fs.writeFileSync(scriptPath, scriptContent, { mode: 0o755 });

      const res = spawnSync('sh', [scriptPath], {
        cwd: tmpDir,
        encoding: 'utf8',
        env: {
          ...process.env,
          PATH: `${binDir}:${process.env.PATH || ''}`,
          STATE_DIR: tmpDir
        }
      });

      const readState = (name) => {
        const filePath = path.join(tmpDir, name);
        return fs.existsSync(filePath) ? fs.readFileSync(filePath, 'utf8') : '';
      };

      return {
        ...res,
        tagLog: readState('tag.log'),
        arriboPolls: Number(readState('arribo_polls').trim() || 0)
      };
    } finally {
      fs.rmSync(tmpDir, { recursive: true, force: true });
    }
  }

  function runWaitScriptScenario(dockerScriptBody) {
    return runScriptScenario(waitScript, dockerScriptBody);
  }

  function runRollbackScriptScenario(dockerScriptBody) {
    return runScriptScenario(rollbackScript, dockerScriptBody);
  }

  // 4a. Happy path: arribo healthy on expected image, cloudflared starts after one poll and stays stable
  {
    const res = runWaitScriptScenario(`
      if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
        echo "sha256:new-image-id"
        exit 0
      fi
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
            echo "running healthy sha256:new-image-id"
            exit 0
            ;;
        esac
      fi
      exit 1
    `);
    assert.equal(res.status, 0, `happy path should exit 0, got ${res.status}:\n${res.stdout}\n${res.stderr}`);
    assert.match(res.stdout, /arribo is healthy/);
    assert.match(res.stdout, /sha256:new-image-id/);
    assert.match(res.stdout, /arribo-cloudflared is running stably/);
  }

  // 4b. Missing arribo-cloudflared fails with diagnostics and rollback hint
  {
    const res = runWaitScriptScenario(`
      if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
        echo "sha256:new-image-id"
        exit 0
      fi
      if [ "$1" = "inspect" ]; then
        case "$*" in
          *" arribo-cloudflared"*)
            echo "Error: No such object: arribo-cloudflared" >&2
            exit 1
            ;;
          *" arribo"*)
            echo "running healthy sha256:new-image-id"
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
      if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
        echo "sha256:new-image-id"
        exit 0
      fi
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
            echo "running healthy sha256:new-image-id"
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
      if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
        echo "sha256:new-image-id"
        exit 0
      fi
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
            echo "running healthy sha256:new-image-id"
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

  // 4e. Stale-image mismatch: healthy arribo on old image must fail after polling with image mismatch diagnostics
  {
    const res = runWaitScriptScenario(`
      if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
        echo "sha256:new-image-id"
        exit 0
      fi
      if [ "$1" = "inspect" ]; then
        case "$*" in
          *" arribo"*)
            count_file="$STATE_DIR/arribo_polls"
            n=$(cat "$count_file" 2>/dev/null || echo 0)
            n=$((n + 1))
            echo "$n" > "$count_file"
            echo "running healthy sha256:old-image-id"
            exit 0
            ;;
        esac
      fi
      if [ "$1" = "logs" ]; then
        echo "serving old build"
        exit 0
      fi
      exit 1
    `);
    assert.notEqual(res.status, 0, 'stale image mismatch must exit non-zero');
    assert.equal(res.arriboPolls, 120, 'stale healthy image should keep polling until timeout');
    const out = res.stdout + res.stderr;
    assert.match(out, /image mismatch/);
    assert.match(out, /expected_image=sha256:new-image-id/);
    assert.match(out, /actual_image=sha256:old-image-id/);
    assert.match(out, /serving old build/);
    assert.match(out, /Roll back:/);
  }

  // 4f. Early exit on target image terminal states: unhealthy, exited, dead
  for (const terminal of [
    { label: 'unhealthy', inspectLine: 'running unhealthy sha256:new-image-id', expectedStatus: 'running', expectedHealth: 'unhealthy' },
    { label: 'exited', inspectLine: 'exited starting sha256:new-image-id', expectedStatus: 'exited', expectedHealth: 'starting' },
    { label: 'dead', inspectLine: 'dead none sha256:new-image-id', expectedStatus: 'dead', expectedHealth: 'none' }
  ]) {
    const res = runWaitScriptScenario(`
      if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
        echo "sha256:new-image-id"
        exit 0
      fi
      if [ "$1" = "inspect" ]; then
        case "$*" in
          *" arribo"*)
            count_file="$STATE_DIR/arribo_polls"
            n=$(cat "$count_file" 2>/dev/null || echo 0)
            n=$((n + 1))
            echo "$n" > "$count_file"
            echo "${terminal.inspectLine}"
            exit 0
            ;;
        esac
      fi
      if [ "$1" = "logs" ]; then
        echo "fatal crash in ${terminal.label}"
        exit 0
      fi
      exit 1
    `);
    assert.notEqual(res.status, 0, `terminal state '${terminal.label}' must exit non-zero`);
    assert.equal(res.arriboPolls, 1, `terminal state '${terminal.label}' must fail fast on first poll instead of polling 120 times`);
    const out = res.stdout + res.stderr;
    assert.match(out, new RegExp(`status=${terminal.expectedStatus}`));
    assert.match(out, new RegExp(`health=${terminal.expectedHealth}`));
    assert.match(out, /expected_image=sha256:new-image-id/);
    assert.match(out, /actual_image=sha256:new-image-id/);
    assert.match(out, new RegExp(`fatal crash in ${terminal.label}`));
    assert.match(out, /Roll back:/);
  }

  // 4g. Container recreation: terminal state on older image is ignored until new image becomes healthy
  {
    const res = runWaitScriptScenario(`
      if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
        echo "sha256:new-image-id"
        exit 0
      fi
      if [ "$1" = "inspect" ]; then
        case "$*" in
          *" arribo-cloudflared"*)
            echo "running true false 0"
            exit 0
            ;;
          *" arribo"*)
            count_file="$STATE_DIR/arribo_polls"
            n=$(cat "$count_file" 2>/dev/null || echo 0)
            n=$((n + 1))
            echo "$n" > "$count_file"
            if [ "$n" -eq 1 ]; then
              echo "exited unhealthy sha256:old-image-id"
            elif [ "$n" -eq 2 ]; then
              echo "running starting sha256:new-image-id"
            else
              echo "running healthy sha256:new-image-id"
            fi
            exit 0
            ;;
        esac
      fi
      exit 1
    `);
    assert.equal(res.status, 0, `recreation transition should exit 0, got ${res.status}:\n${res.stdout}\n${res.stderr}`);
    assert.equal(res.arriboPolls, 3, 'should poll past old-image exited state and starting state until healthy');
    assert.match(res.stdout, /arribo is healthy/);
  }

  // 4h. Missing arribo-arribo:latest image fails immediately with rollback hint
  {
    const res = runWaitScriptScenario(`
      if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
        echo "Error: No such image: arribo-arribo:latest" >&2
        exit 1
      fi
      exit 1
    `);
    assert.notEqual(res.status, 0, 'missing target image must exit non-zero');
    assert.equal(res.arriboPolls, 0, 'should fail before polling container');
    const out = res.stdout + res.stderr;
    assert.match(out, /Could not resolve target image ID/);
    assert.match(out, /Roll back:/);
  }

  // 5a. Rollback step: healthy running arribo tags inspected image ID as arribo-arribo:previous
  {
    const res = runRollbackScriptScenario(`
      if [ "$1" = "inspect" ]; then
        echo "running healthy sha256:healthy-running-id"
        exit 0
      fi
      if [ "$1" = "tag" ]; then
        echo "$2 $3" >> "$STATE_DIR/tag.log"
        exit 0
      fi
      exit 1
    `);
    assert.equal(res.status, 0, `healthy rollback tag should exit 0, got ${res.status}:\n${res.stdout}\n${res.stderr}`);
    assert.equal(res.tagLog.trim(), 'sha256:healthy-running-id arribo-arribo:previous');
    assert.match(res.stdout, /Tagged healthy running image sha256:healthy-running-id as arribo-arribo:previous/);
  }

  // 5b. Rollback step: unhealthy arribo skips retagging so existing :previous stays intact
  {
    const res = runRollbackScriptScenario(`
      if [ "$1" = "inspect" ]; then
        echo "running unhealthy sha256:broken-id"
        exit 0
      fi
      if [ "$1" = "tag" ]; then
        echo "$2 $3" >> "$STATE_DIR/tag.log"
        exit 0
      fi
      exit 1
    `);
    assert.equal(res.status, 0, `unhealthy skip-retag should exit 0, got ${res.status}:\n${res.stdout}\n${res.stderr}`);
    assert.equal(res.tagLog, '', 'unhealthy arribo must not overwrite arribo-arribo:previous');
    assert.match(res.stdout, /Skipping arribo-arribo:previous update/);
  }

  // 5c. Rollback step: stopped/exited arribo skips retagging so existing :previous stays intact
  {
    const res = runRollbackScriptScenario(`
      if [ "$1" = "inspect" ]; then
        echo "exited healthy sha256:stopped-id"
        exit 0
      fi
      if [ "$1" = "tag" ]; then
        echo "$2 $3" >> "$STATE_DIR/tag.log"
        exit 0
      fi
      exit 1
    `);
    assert.equal(res.status, 0, `stopped skip-retag should exit 0, got ${res.status}:\n${res.stdout}\n${res.stderr}`);
    assert.equal(res.tagLog, '', 'stopped arribo must not overwrite arribo-arribo:previous');
    assert.match(res.stdout, /Skipping arribo-arribo:previous update/);
  }

  // 5d. Rollback step: fresh host with missing arribo container logs note and exits 0
  {
    const res = runRollbackScriptScenario(`
      if [ "$1" = "inspect" ]; then
        echo "Error: No such object: arribo" >&2
        exit 1
      fi
      if [ "$1" = "tag" ]; then
        echo "$2 $3" >> "$STATE_DIR/tag.log"
        exit 0
      fi
      exit 1
    `);
    assert.equal(res.status, 0, `missing arribo container should exit 0, got ${res.status}:\n${res.stdout}\n${res.stderr}`);
    assert.equal(res.tagLog, '', 'missing arribo container must not call docker tag');
    assert.match(res.stdout, /No existing arribo container found/);
  }
}

console.log('compose_deploy_cloudflared_test: all checks passed.');
