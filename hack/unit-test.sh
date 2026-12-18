#!/bin/bash
# Run unit tests and generate filtered coverage profile.
set -e
test_pkgs="$(go list ./... | grep -vE '/test/|/hack/validate-crds$')"
if [ "$(go env GOOS)" != linux ]; then
    test_pkgs="$(printf '%s\n' "$test_pkgs" | grep -v '/ptp-tools/gnss-sim')"
fi
SKIP_GNSS_MONITORING=1 go test --tags=unittests $test_pkgs -coverprofile=coverage.raw.out
grep -vE "zz_generated|mock_|/test/|vendor/|/bin/" coverage.raw.out > coverage.out

# Conformance helper packages and gnss-sim are outside the filtered operator module
# graph; run them explicitly so new tests are not silently skipped in CI.
# coverage-gate.sh also runs this script on the PR base ref, where gnss-sim may
# not exist yet — skip gracefully in that case.
go test ./test/pkg/ptphelper/... ./test/pkg/ptptesthelper/... ./test/pkg/pods/...
# Pure testconfig unit tests (exclude discovery helpers that need a live cluster).
go test ./test/pkg/testconfig/ -run 'TestClockNodeInfo|TestHasGNSSDeviceWrapperFindsSibling|TestPreferDiffNodeSolution|TestStripPhc2sysRealtimeOpts|TestIsTelcoGMMode|TestDirectConnectionTopologySolutions' -count=1
# Standalone test tools (profiling harness helpers, ptp-configure). Guarded like
# gnss-sim because coverage-gate.sh also runs this on the base ref.
if [ -d test/tools ]; then
	go test ./test/tools/...
fi
if [ -d ptp-tools/gnss-sim ] && [ "$(go env GOOS)" = linux ]; then
	(cd ptp-tools/gnss-sim && go test ./...)
fi
