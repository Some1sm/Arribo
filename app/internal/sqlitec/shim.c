#include "shim.h"
#include "_cgo_export.h"

#include <math.h>
#include <stdlib.h>
#include <string.h>

// SQLite's own functions, by their stable public ABI. They are weak so that
// cgo's trial link of this package alone succeeds; the final link takes them
// from the go-sqlite3 package, which this package always imports.
#define WEAK __attribute__((weak))
typedef void (*ax_destructor)(void *);
#define AX_TRANSIENT ((ax_destructor)-1)
#define AX_STATIC ((ax_destructor)0)
#define SQLITE_OK 0
#define SQLITE_ERROR 1
#define SQLITE_ROW 100
#define SQLITE_DONE 101
#define SQLITE_INTEGER 1
#define SQLITE_FLOAT 2
#define SQLITE_TEXT 3
#define SQLITE_BLOB 4
#define SQLITE_OPEN_READWRITE 0x00000002
#define SQLITE_OPEN_CREATE 0x00000004
#define SQLITE_OPEN_URI 0x00000040
#define SQLITE_OPEN_NOMUTEX 0x00008000
#define SQLITE_UTF8 1
#define SQLITE_DETERMINISTIC 0x000000800
#define SQLITE_CONFIG_MEMSTATUS 9

extern WEAK int sqlite3_config(int, ...);
extern WEAK int sqlite3_initialize(void);
extern WEAK const char *sqlite3_libversion(void);
extern WEAK int sqlite3_compileoption_used(const char *);
extern WEAK int sqlite3_open_v2(const char *, sqlite3 **, int, const char *);
extern WEAK int sqlite3_close_v2(sqlite3 *);
extern WEAK int sqlite3_extended_result_codes(sqlite3 *, int);
extern WEAK void sqlite3_interrupt(sqlite3 *);
extern WEAK const char *sqlite3_errmsg(sqlite3 *);
extern WEAK const char *sqlite3_errstr(int);
extern WEAK const char *sqlite3_db_filename(sqlite3 *, const char *);
extern WEAK int sqlite3_get_autocommit(sqlite3 *);
extern WEAK int sqlite3_prepare_v3(sqlite3 *, const char *, int, unsigned int, sqlite3_stmt **, const char **);
extern WEAK int sqlite3_finalize(sqlite3_stmt *);
extern WEAK int sqlite3_reset(sqlite3_stmt *);
extern WEAK int sqlite3_step(sqlite3_stmt *);
extern WEAK int sqlite3_clear_bindings(sqlite3_stmt *);
extern WEAK int sqlite3_bind_parameter_count(sqlite3_stmt *);
extern WEAK int sqlite3_bind_null(sqlite3_stmt *, int);
extern WEAK int sqlite3_bind_int64(sqlite3_stmt *, int, long long);
extern WEAK int sqlite3_bind_double(sqlite3_stmt *, int, double);
extern WEAK int sqlite3_bind_text(sqlite3_stmt *, int, const char *, int, ax_destructor);
extern WEAK int sqlite3_bind_blob(sqlite3_stmt *, int, const void *, int, ax_destructor);
extern WEAK int sqlite3_column_count(sqlite3_stmt *);
extern WEAK const char *sqlite3_column_name(sqlite3_stmt *, int);
extern WEAK int sqlite3_column_type(sqlite3_stmt *, int);
extern WEAK long long sqlite3_column_int64(sqlite3_stmt *, int);
extern WEAK double sqlite3_column_double(sqlite3_stmt *, int);
extern WEAK const unsigned char *sqlite3_column_text(sqlite3_stmt *, int);
extern WEAK const void *sqlite3_column_blob(sqlite3_stmt *, int);
extern WEAK int sqlite3_column_bytes(sqlite3_stmt *, int);
extern WEAK long long sqlite3_changes64(sqlite3 *);
extern WEAK long long sqlite3_last_insert_rowid(sqlite3 *);
extern WEAK int sqlite3_create_function_v2(sqlite3 *, const char *, int, int, void *,
                                           void (*)(sqlite3_context *, int, sqlite3_value **),
                                           void (*)(sqlite3_context *, int, sqlite3_value **),
                                           void (*)(sqlite3_context *), void (*)(void *));
extern WEAK void *sqlite3_user_data(sqlite3_context *);
extern WEAK int sqlite3_value_type(sqlite3_value *);
extern WEAK long long sqlite3_value_int64(sqlite3_value *);
extern WEAK double sqlite3_value_double(sqlite3_value *);
extern WEAK const unsigned char *sqlite3_value_text(sqlite3_value *);
extern WEAK const void *sqlite3_value_blob(sqlite3_value *);
extern WEAK int sqlite3_value_bytes(sqlite3_value *);
extern WEAK void sqlite3_result_null(sqlite3_context *);
extern WEAK void sqlite3_result_int64(sqlite3_context *, long long);
extern WEAK void sqlite3_result_double(sqlite3_context *, double);
extern WEAK void sqlite3_result_text(sqlite3_context *, const char *, int, ax_destructor);
extern WEAK void sqlite3_result_blob(sqlite3_context *, const void *, int, ax_destructor);
extern WEAK void sqlite3_result_error(sqlite3_context *, const char *, int);

int ax_init(void) {
  // Without the global allocation counters every malloc inside SQLite would
  // otherwise take a process-wide mutex. Must run before initialisation.
  sqlite3_config(SQLITE_CONFIG_MEMSTATUS, 0);
  return sqlite3_initialize();
}

int ax_open(const char *dsn, sqlite3 **out) {
  // NOMUTEX: database/sql never uses one connection from two goroutines at
  // once, and sqlite3_interrupt is safe without the connection mutex.
  int rc = sqlite3_open_v2(dsn, out,
                           SQLITE_OPEN_READWRITE | SQLITE_OPEN_CREATE | SQLITE_OPEN_URI | SQLITE_OPEN_NOMUTEX,
                           NULL);
  if (rc == SQLITE_OK) sqlite3_extended_result_codes(*out, 1);
  return rc;
}
int ax_close(sqlite3 *db) { return sqlite3_close_v2(db); }
void ax_interrupt(sqlite3 *db) { sqlite3_interrupt(db); }
const char *ax_errmsg(sqlite3 *db) { return sqlite3_errmsg(db); }
const char *ax_errstr(int rc) { return sqlite3_errstr(rc); }
int ax_has_stat4(void) { return sqlite3_compileoption_used("ENABLE_STAT4"); }
const char *ax_version(void) { return sqlite3_libversion(); }
int ax_autocommit(sqlite3 *db) { return sqlite3_get_autocommit(db); }
int ax_in_memory(sqlite3 *db) {
  const char *f = sqlite3_db_filename(db, "main");
  return f == NULL || f[0] == 0;
}

int ax_prepare(sqlite3 *db, const char *sql, int len, sqlite3_stmt **out, int *tail) {
  const char *t = NULL;
  *out = NULL;
  int rc = sqlite3_prepare_v3(db, sql, len, 0, out, &t);
  *tail = t ? (int)(t - sql) : len;
  return rc;
}
int ax_finalize(sqlite3_stmt *st) { return sqlite3_finalize(st); }
int ax_reset(sqlite3_stmt *st) {
  int rc = sqlite3_reset(st);
  sqlite3_clear_bindings(st);
  return rc;
}
int ax_param_count(sqlite3_stmt *st) { return sqlite3_bind_parameter_count(st); }
int ax_column_count(sqlite3_stmt *st) { return sqlite3_column_count(st); }
const char *ax_column_name(sqlite3_stmt *st, int i) { return sqlite3_column_name(st, i); }

static uint32_t get_u32(const unsigned char *p) {
  uint32_t v;
  memcpy(&v, p, 4);
  return v;
}

int ax_bind(sqlite3_stmt *st, const unsigned char *a, int len) {
  int i = 1, pos = 0, rc;
  while (pos < len) {
    switch (a[pos++]) {
      case AX_NULL:
        rc = sqlite3_bind_null(st, i);
        break;
      case AX_INT: {
        int64_t v;
        memcpy(&v, a + pos, 8);
        pos += 8;
        rc = sqlite3_bind_int64(st, i, v);
        break;
      }
      case AX_FLOAT: {
        double v;
        memcpy(&v, a + pos, 8);
        pos += 8;
        rc = sqlite3_bind_double(st, i, v);
        break;
      }
      case AX_TEXT: {
        uint32_t n = get_u32(a + pos);
        pos += 4;
        rc = sqlite3_bind_text(st, i, (const char *)(a + pos), (int)n, AX_TRANSIENT);
        pos += n;
        break;
      }
      default: {
        uint32_t n = get_u32(a + pos);
        pos += 4;
        rc = sqlite3_bind_blob(st, i, a + pos, (int)n, AX_TRANSIENT);
        pos += n;
        break;
      }
    }
    if (rc != SQLITE_OK) return rc;
    i++;
  }
  return SQLITE_OK;
}

int ax_run(sqlite3 *db, sqlite3_stmt *st, const unsigned char *args, int len,
           int64_t *changes, int64_t *last_id) {
  int rc = ax_bind(st, args, len);
  if (rc != SQLITE_OK) return rc;
  do {
    rc = sqlite3_step(st);
  } while (rc == SQLITE_ROW);
  if (rc != SQLITE_DONE) return rc;
  *changes = sqlite3_changes64(db);
  *last_id = sqlite3_last_insert_rowid(db);
  return SQLITE_OK;
}

// ax_run_ints runs a statement with one parameter once for every value.
int ax_run_ints(sqlite3_stmt *st, const int64_t *v, int n) {
  for (int i = 0; i < n; i++) {
    int rc = sqlite3_bind_int64(st, 1, v[i]);
    if (rc != SQLITE_OK) return rc;
    do {
      rc = sqlite3_step(st);
    } while (rc == SQLITE_ROW);
    if (rc != SQLITE_DONE) return rc;
    sqlite3_reset(st);
  }
  return SQLITE_OK;
}

// write_row appends the current row to buf at *pos. Returns 0, or the number
// of bytes the row needs when it does not fit.
static int write_row(sqlite3_stmt *st, int ncol, unsigned char *buf, int cap, int *pos) {
  int p = *pos;
  int64_t need = 0;
  for (int i = 0; i < ncol; i++) {
    int type = sqlite3_column_type(st, i);
    int n = 0;
    const void *data = NULL;
    switch (type) {
      case SQLITE_INTEGER:
      case SQLITE_FLOAT:
        need = 9;
        break;
      case SQLITE_TEXT:
        data = sqlite3_column_text(st, i);
        n = sqlite3_column_bytes(st, i);
        need = 5 + (int64_t)n;
        break;
      case SQLITE_BLOB:
        data = sqlite3_column_blob(st, i);
        n = sqlite3_column_bytes(st, i);
        need = 5 + (int64_t)n;
        break;
      default:
        need = 1;
    }
    if (p + need > cap) {
      int64_t total = p - *pos + need;
      for (int j = i + 1; j < ncol; j++) {
        int t = sqlite3_column_type(st, j);
        total += 9;
        if (t == SQLITE_TEXT || t == SQLITE_BLOB) total += sqlite3_column_bytes(st, j);
      }
      return total > 0x7fffffff ? 0x7fffffff : (int)total;
    }
    switch (type) {
      case SQLITE_INTEGER: {
        int64_t v = sqlite3_column_int64(st, i);
        buf[p] = AX_INT;
        memcpy(buf + p + 1, &v, 8);
        break;
      }
      case SQLITE_FLOAT: {
        double v = sqlite3_column_double(st, i);
        buf[p] = AX_FLOAT;
        memcpy(buf + p + 1, &v, 8);
        break;
      }
      case SQLITE_TEXT:
      case SQLITE_BLOB: {
        uint32_t un = (uint32_t)n;
        buf[p] = type == SQLITE_TEXT ? AX_TEXT : AX_BLOB;
        memcpy(buf + p + 1, &un, 4);
        if (n > 0) memcpy(buf + p + 5, data, n);
        break;
      }
      default:
        buf[p] = AX_NULL;
    }
    p += (int)need;
  }
  *pos = p;
  return 0;
}

// ax_step_rows steps the statement until the buffer is full or the result
// ends, writing each row into buf. It returns SQLITE_ROW when a further call
// is needed (the last row stepped did not fit and is still current: pass
// pending=1), SQLITE_DONE at the end, AX_GROW when even an empty buffer is too
// small for the current row (*used is the size it needs) or an error code.
int ax_step_rows(sqlite3_stmt *st, int pending, unsigned char *buf, int cap, int *used, int *rows) {
  int pos = 0, n = 0, rc = SQLITE_ROW;
  int ncol = 0;
  if (pending) ncol = sqlite3_column_count(st);
  *used = 0;
  *rows = 0;
  for (;;) {
    if (!pending) {
      rc = sqlite3_step(st);
      if (rc != SQLITE_ROW) break;
      // Read after the first step: an automatic re-prepare may change it.
      if (ncol == 0) ncol = sqlite3_column_count(st);
    }
    pending = 0;
    int miss = write_row(st, ncol, buf, cap, &pos);
    if (miss != 0) {
      if (n == 0) {
        *used = miss;
        return AX_GROW;
      }
      break;
    }
    n++;
  }
  *used = pos;
  *rows = n;
  return rc;
}

// ---------------------------------------------------------------- functions

static void go_function(sqlite3_context *ctx, int argc, sqlite3_value **argv) {
  axValue args[8];
  axResult res;
  if (argc > 8) {
    sqlite3_result_error(ctx, "too many arguments", -1);
    return;
  }
  for (int i = 0; i < argc; i++) {
    args[i].type = AX_NULL;
    args[i].p = NULL;
    args[i].n = 0;
    switch (sqlite3_value_type(argv[i])) {
      case SQLITE_INTEGER:
        args[i].type = AX_INT;
        args[i].i = sqlite3_value_int64(argv[i]);
        break;
      case SQLITE_FLOAT:
        args[i].type = AX_FLOAT;
        args[i].d = sqlite3_value_double(argv[i]);
        break;
      case SQLITE_TEXT:
        args[i].type = AX_TEXT;
        args[i].p = (const char *)sqlite3_value_text(argv[i]);
        args[i].n = sqlite3_value_bytes(argv[i]);
        break;
      case SQLITE_BLOB:
        args[i].type = AX_BLOB;
        args[i].p = (const char *)sqlite3_value_blob(argv[i]);
        args[i].n = sqlite3_value_bytes(argv[i]);
        break;
    }
  }
  memset(&res, 0, sizeof res);
  axCallGo((int)(intptr_t)sqlite3_user_data(ctx), argc, args, &res);
  switch (res.type) {
    case AX_INT:
      sqlite3_result_int64(ctx, res.i);
      break;
    case AX_FLOAT:
      sqlite3_result_double(ctx, res.d);
      break;
    case AX_TEXT:
      sqlite3_result_text(ctx, res.p, res.n, free);
      break;
    case AX_BLOB: // an error message
      sqlite3_result_error(ctx, res.p, res.n);
      free(res.p);
      break;
    default:
      sqlite3_result_null(ctx);
  }
}

int ax_create_go_function(sqlite3 *db, const char *name, int nargs, int id) {
  return sqlite3_create_function_v2(db, name, nargs, SQLITE_UTF8 | SQLITE_DETERMINISTIC,
                                    (void *)(intptr_t)id, go_function, NULL, NULL, NULL);
}

// Local time from a table of the zone's offset changes, set once from Go's
// embedded time zone data before any connection is opened.
static int64_t *zone_starts;
static int32_t *zone_offsets;
static int zone_n;

void ax_set_zone(const int64_t *starts_ms, const int32_t *offsets_s, int n) {
  int64_t *s = malloc(sizeof(int64_t) * n);
  int32_t *o = malloc(sizeof(int32_t) * n);
  memcpy(s, starts_ms, sizeof(int64_t) * n);
  memcpy(o, offsets_s, sizeof(int32_t) * n);
  zone_starts = s;
  zone_offsets = o;
  zone_n = n;
}

// arg_ms reads the argument as JavaScript's new Date(Number(x)) would.
// Returns 0 for a falsy value, 1 for a time, -1 when it is not a valid time
// and -2 when the value needs the Go implementation (text or blob).
static int arg_ms(sqlite3_value *v, int64_t *ms) {
  switch (sqlite3_value_type(v)) {
    case SQLITE_INTEGER: {
      int64_t i = sqlite3_value_int64(v);
      if (i == 0) return 0;
      if (i > 8640000000000000LL || i < -8640000000000000LL) return -1;
      *ms = i;
      return 1;
    }
    case SQLITE_FLOAT: {
      double d = sqlite3_value_double(v);
      if (d == 0 || isnan(d)) return 0;
      if (!isfinite(d) || fabs(d) > 8.64e15) return -1;
      *ms = (int64_t)trunc(d);
      return 1;
    }
    case SQLITE_TEXT:
    case SQLITE_BLOB:
      return -2;
  }
  return 0;
}

static int64_t floor_div(int64_t a, int64_t b) {
  int64_t q = a / b;
  return (a % b != 0 && (a < 0) != (b < 0)) ? q - 1 : q;
}

// local_seconds: 0 when ms lies outside the table.
static int local_seconds(int64_t ms, int64_t *out) {
  if (zone_n < 2 || ms < zone_starts[0] || ms >= zone_starts[zone_n - 1]) return 0;
  int lo = 0, hi = zone_n - 1;
  while (hi - lo > 1) {
    int mid = (lo + hi) / 2;
    if (zone_starts[mid] <= ms) lo = mid;
    else hi = mid;
  }
  *out = floor_div(ms, 1000) + zone_offsets[lo];
  return 1;
}

static void put2(char *p, int v) {
  p[0] = (char)('0' + v / 10);
  p[1] = (char)('0' + v % 10);
}

static void hour_function(sqlite3_context *ctx, int argc, sqlite3_value **argv) {
  int64_t ms, sec;
  int k = arg_ms(argv[0], &ms);
  if (k == 0) {
    sqlite3_result_text(ctx, "00", 2, AX_STATIC);
  } else if (k == -1) {
    sqlite3_result_error(ctx, "Invalid time value", -1);
  } else if (k == 1 && local_seconds(ms, &sec)) {
    char b[2];
    put2(b, (int)((sec - floor_div(sec, 86400) * 86400) / 3600));
    sqlite3_result_text(ctx, b, 2, AX_TRANSIENT);
  } else {
    go_function(ctx, argc, argv);
  }
}

static void datetime_function(sqlite3_context *ctx, int argc, sqlite3_value **argv) {
  int64_t ms, sec;
  int k = arg_ms(argv[0], &ms);
  if (k == 0) {
    sqlite3_result_text(ctx, "", 0, AX_STATIC);
  } else if (k == -1) {
    sqlite3_result_error(ctx, "Invalid time value", -1);
  } else if (k == 1 && local_seconds(ms, &sec)) {
    char b[19];
    int64_t days = floor_div(sec, 86400);
    int s = (int)(sec - days * 86400);
    // Civil date from days since 1970-01-01 (Howard Hinnant's algorithm).
    int64_t z = days + 719468;
    int64_t era = floor_div(z, 146097);
    unsigned doe = (unsigned)(z - era * 146097);
    unsigned yoe = (doe - doe / 1460 + doe / 36524 - doe / 146096) / 365;
    unsigned doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    unsigned mp = (5 * doy + 2) / 153;
    unsigned day = doy - (153 * mp + 2) / 5 + 1;
    unsigned month = mp < 10 ? mp + 3 : mp - 9;
    int year = (int)(yoe + era * 400) + (month <= 2);
    put2(b, year / 100);
    put2(b + 2, year % 100);
    b[4] = '-';
    put2(b + 5, (int)month);
    b[7] = '-';
    put2(b + 8, (int)day);
    b[10] = ' ';
    put2(b + 11, s / 3600);
    b[13] = ':';
    put2(b + 14, s / 60 % 60);
    b[16] = ':';
    put2(b + 17, s % 60);
    sqlite3_result_text(ctx, b, 19, AX_TRANSIENT);
  } else {
    go_function(ctx, argc, argv);
  }
}

// ax_create_local_time installs the C versions of two functions also registered
// from Go; the Go ones (by id) still answer what the table does not cover.
int ax_create_local_time(sqlite3 *db, const char *hour_name, int hid, const char *datetime_name, int did) {
  int rc = sqlite3_create_function_v2(db, hour_name, 1, SQLITE_UTF8 | SQLITE_DETERMINISTIC,
                                      (void *)(intptr_t)hid, hour_function, NULL, NULL, NULL);
  if (rc != SQLITE_OK) return rc;
  return sqlite3_create_function_v2(db, datetime_name, 1, SQLITE_UTF8 | SQLITE_DETERMINISTIC,
                                    (void *)(intptr_t)did, datetime_function, NULL, NULL, NULL);
}
