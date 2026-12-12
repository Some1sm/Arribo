const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawn } = require('node:child_process');

const excluded = { 'syntax_check.js': 'run separately by npm run test:syntax' };
const performanceTests = new Set();
const args = process.argv.slice(2);
if (args.some(arg => !['--full', '--list'].includes(arg))) {
  throw new Error('Usage: node test/run.js [--full] [--list]');
}
const files = fs.readdirSync(__dirname).filter(file => file.endsWith('.js') && file !== 'run.js').sort();
const requestedJobs = Number(process.env.ARRIBO_TEST_JOBS);
const maxWorkers = Math.max(1, Math.min(4, Number.isFinite(requestedJobs) && requestedJobs > 0 ? Math.floor(requestedJobs) : os.cpus().length || 1));

function runSuite(file) {
  return new Promise(resolve => {
    const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-suite-'));
    const chunks = [];
    let timedOut = false;
    let settled = false;
    const child = spawn(process.execPath, [path.join(__dirname, file)], {
      cwd: path.join(__dirname, '..'),
      env: { ...process.env, DATA_DIR: scratch, DB_PATH: path.join(scratch, 'history.db'), REPORTS_DIR: path.join(scratch, 'reports') },
      stdio: ['ignore', 'pipe', 'pipe']
    });
    child.stdout.on('data', d => chunks.push({ stream: 'out', data: d }));
    child.stderr.on('data', d => chunks.push({ stream: 'err', data: d }));
    const timer = setTimeout(() => {
      timedOut = true;
      child.kill('SIGTERM');
      setTimeout(() => child.kill('SIGKILL'), 2000).unref();
    }, 180000);
    const finish = (ok, errMsg) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      try {
        fs.rmSync(scratch, { recursive: true, force: true, maxRetries: 3, retryDelay: 200 });
      } catch {
        // Best-effort cleanup of temp scratch directory.
      }
      resolve({ file, ok, errMsg, chunks });
    };
    child.on('error', err => finish(false, err.message));
    child.on('close', (code, signal) => {
      if (timedOut) {
        finish(false, 'timeout after 180000ms');
      } else if (code === 0 && !signal) {
        finish(true, null);
      } else {
        finish(false, `exit ${code}, signal ${signal}`);
      }
    });
  });
}

(async () => {
  const queue = [];
  for (const file of files) {
    const reason = excluded[file] || (!args.includes('--full') && performanceTests.has(file) ? 'Performance suite: use --full' : null);
    if (reason) {
      console.log(`SKIP ${file}: ${reason}`);
      continue;
    }
    if (args.includes('--list')) {
      console.log(`TEST ${file}`);
      continue;
    }
    queue.push(file);
  }
  if (args.includes('--list')) return;

  let failures = 0;
  let passed = 0;
  let nextIdx = 0;
  const workerCount = Math.min(maxWorkers, Math.max(1, queue.length));
  await Promise.all(Array.from({ length: workerCount }, async () => {
    while (nextIdx < queue.length) {
      const file = queue[nextIdx++];
      const res = await runSuite(file);
      process.stdout.write(`\nRUN ${res.file}\n`);
      for (const c of res.chunks) {
        (c.stream === 'err' ? process.stderr : process.stdout).write(c.data);
      }
      if (res.ok) {
        passed++;
      } else {
        failures++;
        console.error(`FAIL ${res.file}: ${res.errMsg}`);
      }
    }
  }));

  console.log(`\nRESULT: ${passed} passed, ${failures} failed (exclusions listed above)`);
  process.exitCode = failures ? 1 : 0;
})();
