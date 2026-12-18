#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

target="${1:-all}"
case "$target" in
    all|ptp-operator|linuxptp-daemon|cloud-event-proxy) ;;
    *)
        echo "Usage: $0 [all|ptp-operator|linuxptp-daemon|cloud-event-proxy] [go build flags...]" >&2
        exit 2
        ;;
esac
if (( $# > 0 )); then
    shift
fi

if [[ "$target" == all || "$target" == ptp-operator ]]; then
    module="$(go list -m)"
    version="${VERSION_OVERRIDE-$(git describe --abbrev=8 --dirty --always 2>/dev/null || echo unknown)}"
    mkdir -p build/_output/bin
    CGO_ENABLED="${CGO_ENABLED:-1}" go build "$@" \
        -ldflags "${GLDFLAGS:-} -X ${module}/version.Version=${version} -s -w" \
        -o build/_output/bin/ptp-operator ./cmd/ptp-operator
fi

if [[ "$target" != ptp-operator ]]; then
    revision="${GIT_COMMIT:-$(git rev-parse HEAD 2>/dev/null || echo unknown)}"
    mkdir -p bin
    if [[ "$target" == all || "$target" == linuxptp-daemon ]]; then
        go build "$@" -ldflags "-X main.GitCommit=${revision}" -o bin/ptp ./cmd/linuxptp-daemon
    fi
    if [[ "$target" == all || "$target" == cloud-event-proxy ]]; then
        go build "$@" -ldflags "-X main.GitCommit=${revision}" -o bin/cloud-event-proxy ./cmd/cloud-event-proxy
    fi
fi
