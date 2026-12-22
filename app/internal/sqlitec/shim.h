// Declarations for the small C layer between Go and SQLite. The SQLite
// library itself is compiled by github.com/mattn/go-sqlite3; its header is
// not exported by that package, so the few functions used are declared here.
#ifndef ARRIBO_SQLITEC_SHIM_H
#define ARRIBO_SQLITEC_SHIM_H

#include <stdint.h>

typedef struct sqlite3 sqlite3;
typedef struct sqlite3_stmt sqlite3_stmt;
typedef struct sqlite3_context sqlite3_context;
typedef struct sqlite3_value sqlite3_value;

// Value tags of the row and argument encoding.
#define AX_NULL 0
#define AX_INT 1
#define AX_FLOAT 2
#define AX_TEXT 3
#define AX_BLOB 4

// ax_step_rows: the current row does not fit in the buffer.
#define AX_GROW (-1)

typedef struct {
  int type;
  int n;
  int64_t i;
  double d;
  const char *p;
} axValue;

typedef struct {
  int type;
  int n;
  int64_t i;
  double d;
  char *p; // malloc'd by Go, freed here
} axResult;

int ax_init(void);
int ax_open(const char *dsn, sqlite3 **out);
int ax_close(sqlite3 *db);
void ax_interrupt(sqlite3 *db);
const char *ax_errmsg(sqlite3 *db);
const char *ax_errstr(int rc);
int ax_in_memory(sqlite3 *db);
int ax_autocommit(sqlite3 *db);
const char *ax_version(void);
int ax_has_stat4(void);

int ax_prepare(sqlite3 *db, const char *sql, int len, sqlite3_stmt **out, int *tail);
int ax_finalize(sqlite3_stmt *st);
int ax_reset(sqlite3_stmt *st);
int ax_param_count(sqlite3_stmt *st);
int ax_column_count(sqlite3_stmt *st);
const char *ax_column_name(sqlite3_stmt *st, int i);
int ax_bind(sqlite3_stmt *st, const unsigned char *args, int len);
int ax_run(sqlite3 *db, sqlite3_stmt *st, const unsigned char *args, int len,
           int64_t *changes, int64_t *last_id);
int ax_run_ints(sqlite3_stmt *st, const int64_t *v, int n);
int ax_step_rows(sqlite3_stmt *st, int pending, unsigned char *buf, int cap, int *used, int *rows);

int ax_create_go_function(sqlite3 *db, const char *name, int nargs, int id);
int ax_create_local_time(sqlite3 *db, const char *hour_name, int hour_id, const char *datetime_name, int datetime_id);
void ax_set_zone(const int64_t *starts_ms, const int32_t *offsets_s, int n);

#endif
