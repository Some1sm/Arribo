'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const { DatabaseSync } = require('node:sqlite');

const {
  backup,
  restore,
  verify,
  REQUIRED_TABLES,
  OLD_REQUIRED_TABLES,
  COMPACT_FORMAT,
  EXPECTED_TABLES,
  SIDECAR_SUFFIXES
} = require('../scripts/history_backup');

const CLI_PATH = path.resolve(__dirname, '..', 'scripts', 'history_backup.js');
const HISTORY_SCHEMA_GO = ['historydb_schema.go', 'historydb_tables.go'].map(f => path.resolve(__dirname, '..', 'app', f));

const tests = [];
function test(name, fn) {
  tests.push({ name, fn });
}

function makeTempDir(prefix = 'arribo-backup-test-') {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

// A file of the layout from before the compact format.
function createFullSchemaDb(dbPath, { journalMode = 'WAL', seed = true } = {}) {
  const db = new DatabaseSync(dbPath);
  if (journalMode) {
    db.exec(`PRAGMA journal_mode = ${journalMode};`);
  }
  for (const table of [...OLD_REQUIRED_TABLES, ...EXPECTED_TABLES.filter(name => !REQUIRED_TABLES.includes(name))]) {
    if (table === 'delay_logs') {
      db.exec(`
        CREATE TABLE IF NOT EXISTS delay_logs (
          id INTEGER PRIMARY KEY AUTOINCREMENT,
          vehicle_id TEXT DEFAULT '',
          line_id TEXT NOT NULL,
          line_code TEXT NOT NULL,
          delay_mins INTEGER DEFAULT 0,
          timestamp INTEGER NOT NULL
        );
      `);
    } else if (table === 'vehicle_snapshots') {
      db.exec(`
        CREATE TABLE IF NOT EXISTS vehicle_snapshots (
          id INTEGER PRIMARY KEY AUTOINCREMENT,
          vehicle_id TEXT NOT NULL,
          line_id TEXT NOT NULL,
          line_code TEXT NOT NULL,
          lat REAL NOT NULL,
          lon REAL NOT NULL,
          timestamp INTEGER NOT NULL
        );
      `);
    } else if (table === 'stop_visits') {
      db.exec(`
        CREATE TABLE IF NOT EXISTS stop_visits (
          id INTEGER PRIMARY KEY AUTOINCREMENT,
          vehicle_id TEXT NOT NULL,
          line_code TEXT NOT NULL,
          stop_name TEXT NOT NULL,
          first_ts INTEGER NOT NULL,
          last_ts INTEGER NOT NULL,
          delay_mins INTEGER NOT NULL,
          sample_count INTEGER NOT NULL
        );
      `);
    } else {
      db.exec(`CREATE TABLE IF NOT EXISTS ${table} (id INTEGER PRIMARY KEY);`);
    }
  }
  if (seed) {
    db.prepare(
      "INSERT INTO delay_logs (vehicle_id, line_id, line_code, delay_mins, timestamp) VALUES (?, ?, ?, ?, ?)"
    ).run('2680', '1', 'L1', 4, 1700000000000);
    db.prepare(
      "INSERT INTO vehicle_snapshots (vehicle_id, line_id, line_code, lat, lon, timestamp) VALUES (?, ?, ?, ?, ?, ?)"
    ).run('2680', '1', 'L1', 41.54, 2.44, 1700000000000);
    db.prepare(
      "INSERT INTO stop_visits (vehicle_id, line_code, stop_name, first_ts, last_ts, delay_mins, sample_count) VALUES (?, ?, ?, ?, ?, ?, ?)"
    ).run('2680', 'L1', 'Pl. Tereses', 1700000000000, 1700000060000, 4, 3);
  }
  return db;
}

// A file of the compact format, with one row of each kind.
function createCompactDb(dbPath, { journalMode = 'WAL' } = {}) {
  const db = new DatabaseSync(dbPath);
  db.exec(`PRAGMA journal_mode = ${journalMode};`);
  for (const table of EXPECTED_TABLES) {
    db.exec(`CREATE TABLE ${table} (id INTEGER PRIMARY KEY);`);
    if (REQUIRED_TABLES.includes(table)) db.exec(`INSERT INTO ${table} VALUES (1);`);
  }
  db.exec(`
    CREATE VIEW stop_visits AS SELECT id FROM visits;
    CREATE VIEW delay_logs AS SELECT id FROM delays;
    PRAGMA user_version = ${COMPACT_FORMAT};
  `);
  return db;
}

function runCli(args) {
  return spawnSync(process.execPath, [CLI_PATH, ...args], {
    encoding: 'utf8'
  });
}

test('exports dedicated restore function alongside backup and verify', () => {
  assert.equal(typeof backup, 'function');
  assert.equal(typeof restore, 'function');
  assert.equal(typeof verify, 'function');
  assert.notEqual(restore, backup);
  assert.deepEqual([...SIDECAR_SUFFIXES], ['-wal', '-shm', '-journal']);
});

test('EXPECTED_TABLES matches all 25 CREATE TABLE definitions of the Go schema', () => {
  const goSource = HISTORY_SCHEMA_GO.map(f => fs.readFileSync(f, 'utf8')).join('\n');
  const goTables = new Set();
  for (const match of goSource.matchAll(/CREATE TABLE IF NOT EXISTS ([a-z_]+)\s*\(/g)) {
    goTables.add(match[1]);
  }
  assert.equal(goTables.size, 25, `expected 25 tables in the Go schema, got ${goTables.size}`);
  assert.deepEqual([...EXPECTED_TABLES].sort(), [...goTables].sort());
  for (const table of REQUIRED_TABLES) assert.ok(goTables.has(table), `${table} must be a Go history table`);
  const format = /historyFormat\s+= (\d+)/.exec(goSource);
  assert.equal(Number(format[1]), COMPACT_FORMAT, 'the script must know the format the server writes');
});

test('a compact history is backed up, verified and restored with its format', () => {
  const dir = makeTempDir();
  try {
    const livePath = path.join(dir, 'live.db');
    const backupPath = path.join(dir, 'backup.db');
    const restoredPath = path.join(dir, 'restored.db');
    const writer = createCompactDb(livePath);
    try {
      writer.exec('PRAGMA wal_autocheckpoint = 0; INSERT INTO visits VALUES (2);');
      const expected = { delays: 1, snapshots: 1, visits: 2 };
      assert.deepEqual(backup(livePath, backupPath), expected);
      assert.deepEqual(verify(backupPath), expected);
      assert.deepEqual(restore(backupPath, restoredPath), expected);
    } finally {
      writer.close();
    }
    const restored = new DatabaseSync(restoredPath, { readOnly: true });
    try {
      assert.equal(restored.prepare('PRAGMA user_version').get().user_version, COMPACT_FORMAT);
      assert.equal(restored.prepare('SELECT count(*) AS n FROM stop_visits').get().n, 2);
    } finally {
      restored.close();
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('a compact history that lost its format number in a dump is still one', () => {
  const dir = makeTempDir();
  try {
    const dbPath = path.join(dir, 'dumped.db');
    const db = createCompactDb(dbPath, { journalMode: 'DELETE' });
    db.exec('PRAGMA user_version = 0;');
    db.close();
    assert.deepEqual(verify(dbPath), { delays: 1, snapshots: 1, visits: 1 });
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('verify() refuses compact histories that lack a table, are unfinished or of an unknown format', () => {
  const dir = makeTempDir();
  try {
    for (const [name, sql, message] of [
      ['missing', 'DROP VIEW stop_visits; DROP TABLE visits;', /missing tables: visits\)/],
      ['names', 'DROP TABLE vehicles;', /missing tables: vehicles\)/],
      ['unfinished', `PRAGMA user_version = -${COMPACT_FORMAT};`, /Unfinished output of arribo migrate/],
      ['future', `PRAGMA user_version = ${COMPACT_FORMAT + 1};`, /Unknown history database format 11/]
    ]) {
      const dbPath = path.join(dir, `${name}.db`);
      const db = createCompactDb(dbPath, { journalMode: 'DELETE' });
      db.exec(sql);
      db.close();
      assert.throws(() => verify(dbPath), message, name);
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('backup and restore capture uncheckpointed live WAL rows with 0600 permissions', () => {
  const dir = makeTempDir();
  try {
    const livePath = path.join(dir, 'live.db');
    const backupPath = path.join(dir, 'backup.db');
    const restoredPath = path.join(dir, 'restored.db');

    const writer = createFullSchemaDb(livePath, { journalMode: 'WAL', seed: true });
    try {
      // Disable autocheckpoint and write additional rows that live in the WAL file.
      writer.exec('PRAGMA wal_autocheckpoint = 0;');
      writer.prepare(
        "INSERT INTO delay_logs (vehicle_id, line_id, line_code, delay_mins, timestamp) VALUES (?, ?, ?, ?, ?)"
      ).run('2681', '2', 'L2', 7, 1700000100000);
      writer.prepare(
        "INSERT INTO stop_visits (vehicle_id, line_code, stop_name, first_ts, last_ts, delay_mins, sample_count) VALUES (?, ?, ?, ?, ?, ?, ?)"
      ).run('2681', 'L2', 'Cirera', 1700000100000, 1700000160000, 7, 2);

      assert.equal(fs.existsSync(`${livePath}-wal`), true, 'live WAL sidecar should exist');

      const backupSummary = backup(livePath, backupPath);
      assert.deepEqual(backupSummary, { delays: 2, snapshots: 1, visits: 2 });
      assert.equal(fs.existsSync(backupPath), true);

      const restoreSummary = restore(livePath, restoredPath);
      assert.deepEqual(restoreSummary, { delays: 2, snapshots: 1, visits: 2 });
      assert.equal(fs.existsSync(restoredPath), true);

      if (process.platform !== 'win32') {
        assert.equal(fs.statSync(backupPath).mode & 0o777, 0o600);
        assert.equal(fs.statSync(restoredPath).mode & 0o777, 0o600);
      }

      // Open restored DB cleanly and confirm all WAL rows are present without sidecars.
      const checkDb = new DatabaseSync(restoredPath, { readOnly: true });
      try {
        assert.equal(checkDb.prepare('SELECT count(*) AS c FROM delay_logs').get().c, 2);
        assert.equal(checkDb.prepare('SELECT count(*) AS c FROM stop_visits').get().c, 2);
      } finally {
        checkDb.close();
      }
    } finally {
      writer.close();
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('backup and restore reject targets with leftover -wal, -shm, or -journal sidecars', () => {
  const dir = makeTempDir();
  try {
    const sourcePath = path.join(dir, 'source.db');
    const sourceDb = createFullSchemaDb(sourcePath, { journalMode: 'DELETE', seed: true });
    sourceDb.close();

    for (const op of [
      { name: 'backup', fn: backup },
      { name: 'restore', fn: restore }
    ]) {
      for (const suffix of SIDECAR_SUFFIXES) {
        const targetPath = path.join(dir, `${op.name}-${suffix.slice(1)}.db`);
        const sidecarPath = `${targetPath}${suffix}`;
        fs.writeFileSync(sidecarPath, 'stale-sidecar-bytes');

        assert.throws(
          () => op.fn(sourcePath, targetPath),
          /sidecar exists/i,
          `${op.name} must reject target when ${suffix} sidecar exists`
        );
        assert.equal(fs.existsSync(targetPath), false, `${op.name} must not create target file`);
        assert.equal(fs.existsSync(sidecarPath), true, `${op.name} must not mutate existing sidecar`);
      }
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('backup and restore sync staging file and destination parent directory via fs.fsyncSync', () => {
  const dir = makeTempDir();
  const originalFsyncSync = fs.fsyncSync;
  try {
    const sourcePath = path.join(dir, 'source.db');
    const sourceDb = createFullSchemaDb(sourcePath, { journalMode: 'DELETE', seed: true });
    sourceDb.close();

    for (const [name, fn] of [['backup', backup], ['restore', restore]]) {
      const targetPath = path.join(dir, `${name}-synced.db`);
      const syncedFds = [];
      fs.fsyncSync = fd => {
        syncedFds.push(fd);
        return originalFsyncSync.call(fs, fd);
      };
      try {
        fn(sourcePath, targetPath);
      } finally {
        fs.fsyncSync = originalFsyncSync;
      }
      const expectedMinCalls = process.platform === 'win32' ? 1 : 2;
      assert.ok(
        syncedFds.length >= expectedMinCalls,
        `${name} expected at least ${expectedMinCalls} fs.fsyncSync calls, got ${syncedFds.length}`
      );
    }
  } finally {
    fs.fsyncSync = originalFsyncSync;
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('verify() runs in immutable read-only mode without creating -shm in a WAL directory', () => {
  const dir = makeTempDir();
  try {
    const dbPath = path.join(dir, 'archive #1.db');
    const db = createFullSchemaDb(dbPath, { journalMode: 'WAL', seed: true });
    db.exec('PRAGMA wal_checkpoint(TRUNCATE);');
    db.close();

    // Place a -wal sidecar next to the archive and ensure no -shm exists.
    fs.writeFileSync(`${dbPath}-wal`, 'stale-wal-content');
    if (fs.existsSync(`${dbPath}-shm`)) fs.unlinkSync(`${dbPath}-shm`);

    const beforeEntries = fs.readdirSync(dir).sort();
    const summary = verify(dbPath);
    const afterEntries = fs.readdirSync(dir).sort();

    assert.deepEqual(summary, { delays: 1, snapshots: 1, visits: 1 });
    assert.equal(fs.existsSync(`${dbPath}-shm`), false, 'verify() must not create a -shm sidecar');
    assert.deepEqual(afterEntries, beforeEntries, 'verify() must not mutate directory entries');
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('verify() fails when raw history tables such as stop_visits are missing', () => {
  const dir = makeTempDir();
  try {
    const dbPath = path.join(dir, 'incomplete.db');
    const db = createFullSchemaDb(dbPath, { journalMode: 'DELETE', seed: true });
    db.exec('DROP TABLE stop_visits; DROP TABLE schema_migrations;');
    db.close();

    assert.throws(
      () => verify(dbPath),
      err => /missing tables:/.test(err.message) && err.message.includes('stop_visits') && !err.message.includes('schema_migrations')
    );
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('an older archive without derived tables (e.g. schema_migrations) still verifies and restores', () => {
  const dir = makeTempDir();
  try {
    const dbPath = path.join(dir, 'older.db');
    const restoredPath = path.join(dir, 'older-restored.db');
    const db = createFullSchemaDb(dbPath, { journalMode: 'DELETE', seed: true });
    db.exec('DROP TABLE schema_migrations; DROP TABLE rail_trip_last_seen;');
    db.close();

    const expected = { delays: 1, snapshots: 1, visits: 1, missingTables: ['rail_trip_last_seen', 'schema_migrations'] };
    assert.deepEqual(verify(dbPath), expected);
    assert.deepEqual(restore(dbPath, restoredPath), expected);
    assert.equal(fs.existsSync(restoredPath), true);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('verify() fails on multi-row PRAGMA integrity_check errors', () => {
  const dir = makeTempDir();
  try {
    const dbPath = path.join(dir, 'corrupt.db');
    const db = createFullSchemaDb(dbPath, { journalMode: 'DELETE', seed: true });
    db.exec(`
      CREATE INDEX idx_test_delay_veh ON delay_logs(vehicle_id);
      CREATE INDEX idx_test_delay_line ON delay_logs(line_code);
    `);
    db.prepare(
      "INSERT INTO delay_logs (vehicle_id, line_id, line_code, delay_mins, timestamp) VALUES (?, ?, ?, ?, ?)"
    ).run('SENTINEL_VEH_AAAA', '9', 'SENTINEL_LINE_BBBB', 5, 1700000200000);
    db.close();

    // Mutate only the table record's sentinel values so both indexes disagree -> multiple integrity_check rows.
    const raw = fs.readFileSync(dbPath);
    const vehNeedle = Buffer.from('SENTINEL_VEH_AAAA');
    const lineNeedle = Buffer.from('SENTINEL_LINE_BBBB');
    const vehPos = raw.indexOf(vehNeedle);
    const linePos = raw.indexOf(lineNeedle);
    assert.ok(vehPos > 0 && linePos > 0, 'sentinels must exist in database bytes');
    Buffer.from('SENTINEL_VEH_ZZZZ').copy(raw, vehPos);
    Buffer.from('SENTINEL_LINE_ZZZZ').copy(raw, linePos);
    fs.writeFileSync(dbPath, raw);

    // Confirm PRAGMA integrity_check genuinely emits > 1 error row.
    const inspectDb = new DatabaseSync(dbPath, { readOnly: true });
    let rows;
    try {
      rows = inspectDb.prepare('PRAGMA integrity_check').all();
    } finally {
      inspectDb.close();
    }
    assert.ok(rows.length > 1, `expected >1 integrity_check rows, got ${rows.length}`);

    assert.throws(() => verify(dbPath), /Database integrity check failed/);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('CLI returns exit code 0 on valid backup/verify/restore and non-zero on guard failures', () => {
  const dir = makeTempDir();
  try {
    const sourcePath = path.join(dir, 'source.db');
    const backupPath = path.join(dir, 'cli-backup.db');
    const restoredPath = path.join(dir, 'cli-restored.db');
    const staleTargetPath = path.join(dir, 'cli-stale.db');
    const missingTablePath = path.join(dir, 'cli-missing-table.db');

    const srcDb = createFullSchemaDb(sourcePath, { journalMode: 'WAL', seed: true });
    srcDb.close();

    const badUsage = runCli(['backup', sourcePath]);
    assert.notEqual(badUsage.status, 0);

    const backupRes = runCli(['backup', sourcePath, backupPath]);
    assert.equal(backupRes.status, 0, backupRes.stderr);
    assert.deepEqual(JSON.parse(backupRes.stdout.trim()), {
      operation: 'backup',
      delays: 1,
      snapshots: 1,
      visits: 1
    });

    const verifyRes = runCli(['verify', backupPath]);
    assert.equal(verifyRes.status, 0, verifyRes.stderr);
    assert.deepEqual(JSON.parse(verifyRes.stdout.trim()), {
      operation: 'verify',
      delays: 1,
      snapshots: 1,
      visits: 1
    });

    const restoreRes = runCli(['restore', backupPath, restoredPath]);
    assert.equal(restoreRes.status, 0, restoreRes.stderr);
    assert.deepEqual(JSON.parse(restoreRes.stdout.trim()), {
      operation: 'restore',
      delays: 1,
      snapshots: 1,
      visits: 1
    });

    // Existing destination must exit non-zero.
    const overwriteRes = runCli(['restore', backupPath, restoredPath]);
    assert.notEqual(overwriteRes.status, 0);

    // Destination with stale -wal sidecar must exit non-zero and not create target.
    fs.writeFileSync(`${staleTargetPath}-wal`, 'stale-wal');
    const sidecarRes = runCli(['restore', backupPath, staleTargetPath]);
    assert.notEqual(sidecarRes.status, 0);
    assert.equal(fs.existsSync(staleTargetPath), false);

    // Database missing core tables must exit non-zero on verify.
    const incompleteDb = createFullSchemaDb(missingTablePath, { journalMode: 'DELETE', seed: true });
    incompleteDb.exec('DROP TABLE stop_visits;');
    incompleteDb.close();
    const missingRes = runCli(['verify', missingTablePath]);
    assert.notEqual(missingRes.status, 0);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

let failed = 0;
for (const { name, fn } of tests) {
  try {
    fn();
    console.log(`PASS ${name}`);
  } catch (err) {
    failed++;
    console.error(`FAIL ${name}: ${err.stack || err.message}`);
  }
}

console.log(`history_backup_test: ${tests.length - failed} passed, ${failed} failed`);
process.exitCode = failed ? 1 : 0;
