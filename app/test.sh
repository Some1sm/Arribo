#!/bin/sh
# The whole Go suite, faster than `go test ./...`: one compiled test binary, every
# test once, split over several processes. The deploy workflow runs this.
#
#   sh test.sh          gofmt, go vet and every test
#   sh test.sh --race   every test with the race detector (needs glibc: golang:1.26)
#
# TEST_PROCS sets the number of processes (default: 4, or 3 with --race).
# It fails if a test fails, if a process stops early, or if the number of tests
# that ran is not the number of tests in the binary.
set -u
cd "$(dirname "$0")" || exit 1
export CGO_ENABLED=1 GOFLAGS="${GOFLAGS:--tags=sqlite_stat4}"

race=""
[ "${1:-}" = "--race" ] && race="-race"
procs=${TEST_PROCS:-$([ -n "$race" ] && echo 3 || echo 4)}

# These measure how long an answer takes while the disk is busy: they run alone,
# after the others, so that the load of the other processes cannot fail them.
alone='^(TestPruneOldRecordsConcurrentReadsAndWrites|TestWorkerPingAndWriteResponsiveDuringConcurrentReads)$'

out=$(mktemp -d) || exit 1
trap 'rm -rf "$out"' EXIT
trap 'exit 1' INT TERM
start=$(date +%s)
say() { echo "[$(($(date +%s) - start)) s] $*"; }
fail() { say "FAILED: $1"; echo "$1" >>"$out/failed"; }

if [ -z "$race" ]; then
  unformatted=$(gofmt -l .)
  if [ -n "$unformatted" ]; then
    echo "gofmt would change:"; echo "$unformatted"
    exit 1
  fi
  (go vet ./... >"$out/vet.log" 2>&1 && say "go vet: ok" || { cat "$out/vet.log"; fail "go vet"; }) &
fi
(go test $race -count=1 ./internal/... >"$out/internal.log" 2>&1 && say "internal packages: ok" ||
  { cat "$out/internal.log"; fail "internal packages"; }) &

if ! go test $race -c -o "$out/arribo.test" .; then
  wait
  say "FAILED: the tests do not compile"
  exit 1
fi
"$out/arribo.test" -test.list . | grep -E '^(Test|Example|Fuzz)' >"$out/all" || true
total=$(grep -c . "$out/all")
[ "$total" -gt 0 ] || { wait; say "FAILED: no tests found"; exit 1; }
say "compiled; $total tests in $procs processes"

# run <name> <regular expression>: only a failed process prints its output, and
# the end of the report names what failed in it.
run() {
  "$out/arribo.test" -test.count=1 -test.timeout=10m -test.v -test.run "$2" >"$out/$1.log" 2>&1
  code=$?
  if [ $code -eq 0 ]; then
    say "$1: ok"
  else
    grep -vE '^=== (RUN|PAUSE|CONT|NAME)|^ *--- (PASS|SKIP)' "$out/$1.log"
    fail "$1 (exit $code)"
    grep -E '^ *--- FAIL|^panic:|^WARNING: DATA RACE|^ +[A-Za-z0-9_]+_test\.go:[0-9]+: ' "$out/$1.log" | sort -u | head -40 >>"$out/failed"
  fi
}

grep -vE "$alone" "$out/all" >"$out/together"
i=0
while [ "$i" -lt "$procs" ]; do
  names=$(awk -v i="$i" -v n="$procs" 'NR % n == i { printf "%s%s", s, $0; s = "|" }' "$out/together")
  [ -z "$names" ] || run "part-$((i + 1))" "^($names)\$" &
  i=$((i + 1))
done
wait
if grep -qE "$alone" "$out/all"; then run "alone" "$alone"; fi

ran=$(cat "$out"/part-*.log "$out"/alone.log 2>/dev/null | grep -cE '^=== RUN   [^/]+$')
say "$ran of $total tests ran"
[ "$ran" -eq "$total" ] || fail "$ran tests ran, not $total"
if [ -e "$out/failed" ]; then
  echo "Failed:"; sed 's/^/  /' "$out/failed"
  exit 1
fi
say "everything passed"
