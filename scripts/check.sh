#!/bin/sh
set -eu

ROOT=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"

TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/delegator-check.XXXXXX")
JOBS_FILE="$TMP_DIR/jobs"
: > "$JOBS_FILE"

cleanup_tmp() {
	rm -rf "$TMP_DIR"
}
cleanup_interrupt() {
	if [ -f "$JOBS_FILE" ]; then
		while read -r pid _; do
			kill "$pid" 2>/dev/null || true
		done < "$JOBS_FILE"
	fi
	rm -rf "$TMP_DIR"
}
trap cleanup_tmp EXIT
trap 'cleanup_interrupt; exit 129' HUP
trap 'cleanup_interrupt; exit 130' INT
trap 'cleanup_interrupt; exit 143' TERM

start_job() {
	name=$1
	shift
	log="$TMP_DIR/$name.log"
	"$@" >"$log" 2>&1 &
	pid=$!
	printf '%s %s\n' "$pid" "$name" >> "$JOBS_FILE"
}

start_job install-test just install-test
start_job archivecheck just archivecheck
start_job fmtcheck just fmtcheck
start_job vet just vet
start_job lint just lint
start_job linelength just linelength
start_job covercheck just covercheck
start_job docs-check just docs-check
start_job analytics-contract-check just analytics-contract-check
start_job release-test just release-test
start_job changelog-test just changelog-test
start_job integration-output-test python3 scripts/test-integration-output.py
start_job pre-commit-test python3 scripts/test-pre-commit.py

status=0
while read -r pid name; do
	log="$TMP_DIR/$name.log"
	if wait "$pid"; then
		printf 'ok   %s\n' "$name"
		if [ "$name" = "covercheck" ]; then
			grep '^covercheck:' "$log" || true
		fi
	else
		rc=$?
		printf 'FAIL %s (exit %d)\n' "$name" "$rc" >&2
		cat "$log" >&2
		status=1
	fi
done < "$JOBS_FILE"

exit "$status"
