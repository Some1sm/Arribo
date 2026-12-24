'use strict';

const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const { pathToFileURL } = require('node:url');
const { DatabaseSync } = require('node:sqlite');

const SIDECAR_SUFFIXES = Object.freeze(['-wal', '-shm', '-journal']);

// PRAGMA user_version of the compact format (app/historydb_schema.go). Older
// archives have 0 and hold delay_logs and stop_visits as plain tables.
const COMPACT_FORMAT = 10;

// Tables an archive must hold to be accepted at all: the raw history the
// worker cannot rebuild. Every other table in EXPECTED_TABLES is created by
// the server on open (CREATE TABLE IF NOT EXISTS) or rebuilt from the raw
// rows, so an archive taken before it existed (e.g. schema_migrations, added
// 2026-12-16) must still verify and restore; its absence is reported instead.
const REQUIRED_TABLES = Object.freeze([
  'vehicle_snapshots', 'delays', 'visits', 'delay_kinds', 'visit_kinds', 'vehicles', 'operators'
]);
const OLD_REQUIRED_TABLES = Object.freeze(['vehicle_snapshots', 'delay_logs', 'stop_visits']);

// Every table the server creates (kept in sync by test/history_backup_test.js).
const EXPECTED_TABLES = Object.freeze([
  ...REQUIRED_TABLES,
  'hourly_visit_rollup_progress',
  'hourly_line_visit_stats',
  'hourly_rollup_progress',
  'hourly_line_stats',
  'gps_gaps',
  'rail_cancellations',
  'rail_platforms',
  'speed_sections',
  'rail_hourly_stats',
  'rail_daily_station_stats',
  'rail_rollup_progress',
  'rail_hourly_station_stats',
  'rail_station_hourly_progress',
  'rail_trip_last_seen',
  'rail_trip_rollup_progress',
  'rail_daily_cancellations',
  'rail_cancel_rollup_progress',
  'schema_migrations'
]);

const DIR_FSYNC_UNSUPPORTED_CODES = new Set([
  'EINVAL',
  'EROFS',
  'EPERM',
  'EBADF',
  'EISDIR',
  'ENOTSUP',
  'EOPNOTSUPP'
]);

function pathExists(targetPath) {
  try {
    fs.lstatSync(targetPath);
    return true;
  } catch (err) {
    if (err && err.code === 'ENOENT') return false;
    throw err;
  }
}

function toImmutableUri(filePath) {
  const url = pathToFileURL(path.resolve(filePath));
  url.searchParams.set('immutable', '1');
  return url.href;
}

function fsyncFile(filePath) {
  const fd = fs.openSync(filePath, 'r+');
  try {
    fs.fsyncSync(fd);
  } finally {
    fs.closeSync(fd);
  }
}

function fsyncDirectory(dirPath) {
  if (process.platform === 'win32') return;
  let fd;
  try {
    fd = fs.openSync(dirPath, 'r');
    fs.fsyncSync(fd);
  } catch (err) {
    if (!err || !DIR_FSYNC_UNSUPPORTED_CODES.has(err.code)) {
      throw err;
    }
  } finally {
    if (fd !== undefined) fs.closeSync(fd);
  }
}

function assertExistingFile(filePath, label) {
  let stat;
  try {
    stat = fs.statSync(filePath);
  } catch {
    throw new Error(`${label} must be an existing database`);
  }
  if (!stat.isFile()) {
    throw new Error(`${label} must be an existing database`);
  }
}

function assertCleanDestination(source, destination) {
  const parentDir = path.dirname(destination);
  let parentStat;
  try {
    parentStat = fs.statSync(parentDir);
  } catch {
    throw new Error('Destination parent must exist');
  }
  if (!parentStat.isDirectory()) {
    throw new Error('Destination parent must exist');
  }
  if (source === destination || pathExists(destination)) {
    throw new Error('Refusing to overwrite destination');
  }
  for (const suffix of SIDECAR_SUFFIXES) {
    const sidecar = `${destination}${suffix}`;
    if (pathExists(sidecar)) {
      throw new Error(`Refusing to write destination while sidecar exists: ${sidecar}`);
    }
  }
}

function verify(file) {
  const resolved = path.resolve(file);
  assertExistingFile(resolved, 'Target');
  const db = new DatabaseSync(toImmutableUri(resolved), { readOnly: true });
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const integrityRows = db.prepare('PRAGMA integrity_check').all();
    if (integrityRows.length !== 1 || integrityRows[0].integrity_check !== 'ok') {
      const details = integrityRows
        .map(row => row && row.integrity_check)
        .filter(Boolean)
        .join('; ');
      throw new Error(details ? `Database integrity check failed: ${details}` : 'Database integrity check failed');
    }
    const tables = new Set(
      db.prepare("SELECT name FROM sqlite_master WHERE type='table'").all().map(row => row.name)
    );
    let { user_version: format } = db.prepare('PRAGMA user_version').get();
    // The text of a `.dump` (borgmatic's nightly copy) leaves the number out;
    // the server writes it back when it opens the file.
    if (format === 0 && REQUIRED_TABLES.every(name => tables.has(name))) format = COMPACT_FORMAT;
    if (format !== 0 && format !== COMPACT_FORMAT) {
      throw new Error(format === -COMPACT_FORMAT
        ? 'Unfinished output of arribo migrate: run the same command again to finish it'
        : `Unknown history database format ${format}`);
    }
    const compact = format === COMPACT_FORMAT;
    const missingTables = (compact ? REQUIRED_TABLES : OLD_REQUIRED_TABLES).filter(name => !tables.has(name));
    if (missingTables.length > 0) {
      throw new Error(`Not an Arribo history database (missing tables: ${missingTables.join(', ')})`);
    }
    const summary = {
      delays: db.prepare(`SELECT count(*) AS count FROM ${compact ? 'delays' : 'delay_logs'}`).get().count,
      snapshots: db.prepare('SELECT count(*) AS count FROM vehicle_snapshots').get().count,
      visits: db.prepare(`SELECT count(*) AS count FROM ${compact ? 'visits' : 'stop_visits'}`).get().count
    };
    const absentTables = EXPECTED_TABLES.filter(name => !tables.has(name) && (compact || !REQUIRED_TABLES.includes(name)));
    if (absentTables.length > 0) summary.missingTables = absentTables;
    return summary;
  } finally {
    db.close();
  }
}

function publishVerifiedCopy(source, destination) {
  const resolvedSource = path.resolve(source);
  const resolvedDestination = path.resolve(destination);
  assertExistingFile(resolvedSource, 'Source');
  assertCleanDestination(resolvedSource, resolvedDestination);
  const staging = `${resolvedDestination}.${crypto.randomUUID()}.partial`;
  let db;
  try {
    db = new DatabaseSync(resolvedSource, { readOnly: true });
    db.exec('PRAGMA busy_timeout = 5000');
    db.prepare('VACUUM INTO ?').run(staging);
    db.close();
    db = null;
    if (process.platform !== 'win32') {
      fs.chmodSync(staging, 0o600);
    }
    fsyncFile(staging);
    const summary = verify(staging);
    // Hard-link publication is atomic and fails if destination appeared meanwhile.
    fs.linkSync(staging, resolvedDestination);
    fsyncDirectory(path.dirname(resolvedDestination));
    return summary;
  } finally {
    if (db) db.close();
    if (pathExists(staging)) fs.unlinkSync(staging);
  }
}

function backup(source, destination) {
  return publishVerifiedCopy(source, destination);
}

function restore(source, destination) {
  return publishVerifiedCopy(source, destination);
}

if (require.main === module) {
  const [mode, source, target] = process.argv.slice(2);
  try {
    if (!['backup', 'restore', 'verify'].includes(mode) || !source || (mode !== 'verify' && !target)) {
      throw new Error('Usage: node scripts/history_backup.js backup|restore SOURCE NEW_TARGET; or verify FILE');
    }
    let result;
    if (mode === 'verify') {
      result = verify(path.resolve(source));
    } else if (mode === 'restore') {
      result = restore(source, target);
    } else {
      result = backup(source, target);
    }
    console.log(JSON.stringify({ operation: mode, ...result }));
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}

module.exports = {
  backup,
  restore,
  verify,
  REQUIRED_TABLES,
  OLD_REQUIRED_TABLES,
  COMPACT_FORMAT,
  EXPECTED_TABLES,
  SIDECAR_SUFFIXES
};
