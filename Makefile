# perf runs the performance budgets (scripts/perf.sh); `go test ./...` skips them.
.PHONY: perf
perf:
	./scripts/perf.sh
