#!/bin/sh
# Runs the performance budgets (internal/app/perf_test.go) and prints each
# case's median against its budget: scripts/perf.sh [go test flags].
#
# They time real work, so they run one at a time, without the race detector,
# and only when asked (PENNE_PERF=1). The first run writes the generated
# projects (100k files) under $PENNE_PERF_DIR or the temp folder, and keeps
# them. PENNE_PERF_SCALE=2 doubles the budgets for a slower machine;
# PENNE_PERF_ROUNDS=n changes the five measurements each median is taken of.
set -eu
cd "$(dirname "$0")/.."
PENNE_PERF=1 exec go test ./internal/app -run '^TestPerf' -count=1 -p 1 -timeout 30m -v "$@"
