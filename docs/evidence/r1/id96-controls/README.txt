Scratch clone (git clone --no-local) of ceda1f345300be6ae1ef16e94791e1bfc12120b8 with only internal/drill/drill_test.go and tests/repo/drill_host_test.go from the ID96 change; scripts/drill.sh and internal/drill/drill.go are the old code.
command: go test -count=1 -v -run "TestLeftoversDatabaseKeptByTheRunsDestroy|TestDrillHostStartsPostgresBeforeTheDriverUnwinds" ./internal/drill/ ./tests/repo/
exit status: 1
