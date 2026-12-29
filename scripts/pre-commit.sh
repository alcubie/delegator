#!/bin/sh
set -eu

ROOT=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"

TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/delegator-pre-commit.XXXXXX")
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

changed=$(git diff --cached --name-only --diff-filter=ACMR)
if [ -z "$changed" ]; then
	tracked=$(git diff --name-only --diff-filter=ACMR)
	untracked=$(git ls-files --others --exclude-standard)
	changed=$(printf '%s\n%s\n' "$tracked" "$untracked" | sed '/^$/d')
fi

run_install_test=0
run_release_test=0
run_docs_check=0
run_go_test=0

if [ -n "$changed" ]; then
	set -f
	old_ifs=$IFS
	IFS='
'
	for file in $changed; do
		case "$file" in
			install.sh | install.ps1 | scripts/test-install*)
				run_install_test=1
				;;
		esac
		case "$file" in
			.goreleaser.yaml | .github/workflows/release.yml | cmd/dg-release-check/* | scripts/*release*)
				run_release_test=1
				;;
		esac
		case "$file" in
			cmd/dg-docs/* | internal/cli/* | docs/* | mkdocs.yml)
				run_docs_check=1
				;;
		esac
		case "$file" in
			*.go | go.mod | go.sum | scripts/test-go.sh)
				run_go_test=1
				;;
		esac
	done
	IFS=$old_ifs
	set +f
fi

start_job archivecheck just archivecheck
start_job fmtcheck just fmtcheck
start_job vet just vet
start_job lint just lint
start_job linelength just linelength
start_job analytics-contract-check just analytics-contract-check
start_job changelog-test just changelog-test

if [ "$run_install_test" -eq 1 ]; then
	start_job install-test just install-test
else
	printf 'skip install-test\n'
fi

if [ "$run_release_test" -eq 1 ]; then
	start_job release-test just release-test
else
	printf 'skip release-test\n'
fi

if [ "$run_docs_check" -eq 1 ]; then
	start_job docs-check just docs-check
else
	printf 'skip docs-check\n'
fi

if [ "$run_go_test" -eq 1 ]; then
	start_job test-go ./scripts/test-go.sh
else
	printf 'skip test-go\n'
fi

status=0
while read -r pid name; do
	log="$TMP_DIR/$name.log"
	if wait "$pid"; then
		printf 'ok   %s\n' "$name"
	else
		rc=$?
		printf 'FAIL %s (exit %d)\n' "$name" "$rc" >&2
		cat "$log" >&2
		status=1
	fi
done < "$JOBS_FILE"

exit "$status"
