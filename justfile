BIN := "dg"
PKG := "github.com/alcubie/delegator"
NOTICE_FILES := "LICENSE PRIVACY.md SECURITY.md TRADEMARKS.md THIRD_PARTY_NOTICES.md"

# VERSION identifies the source tree through git describe: tag or commit, plus
# -dirty for uncommitted changes. dg version exposes it to users and clients.

VERSION := `git describe --tags --always --dirty`
LDFLAGS := "-X " + PKG + "/internal/cli.Version=" + VERSION

# COVER_MIN sets the minimum statement coverage for COVER_PKGS. Measure
# internal packages, excluding command entry points without dedicated tests.

COVER_MIN := "75"
COVER_PKGS := "./internal/..."
DOCS_REFERENCE := "docs/public/reference"
MKDOCS := "mkdocs"
GORELEASER_VERSION := "v2.17.1"
POWERSHELL := "pwsh"
GORELEASER := "go run github.com/goreleaser/goreleaser/v2@" + GORELEASER_VERSION
SNAPSHOT_VERSION := "0.0.0-snapshot-" + `git rev-parse --short=7 HEAD`
VALIDATION_VERSION := "0.0.0-validate"
INTEGRATION_ARGS := ""
RELEASE_NOTES_AGENT := "claude -p"
RELEASE_NOTES_SYNC_ARGS := ""

default:
    @just --list

build:
    go build -ldflags "{{ LDFLAGS }}" -o {{ BIN }} ./cmd/dg

# Install dg for local development and refresh goenv shims when available.
install:
    go install -ldflags "{{ LDFLAGS }}" ./cmd/dg
    @command -v goenv >/dev/null && goenv rehash || true
    @dir=$(go env GOBIN); dir=${dir:-$(go env GOPATH | cut -d: -f1)/bin}; \
    echo "dg was installed to $dir/dg"; \
    command -v dg >/dev/null || echo "$dir is not on your PATH. Add it to run dg by name."

install-test:
    ./scripts/test-install.sh

install-test-windows:
    {{ POWERSHELL }} -NoProfile -ExecutionPolicy Bypass -File scripts/test-install.ps1

test: install-test analytics-contract-check
    ./scripts/test-go.sh

analytics-contract-check:
    python3 scripts/check-analytics-contract.py

# The test needs PyYAML, which MkDocs installs. Run it with the interpreter in
# the shebang of the mkdocs command, so no separate PyYAML install is needed.
[script("sh")]
release-test:
    set -eu
    mkdocs_path=$(command -v {{ MKDOCS }})
    python=$(head -n 1 "$mkdocs_path" | sed -n 's/^#![[:space:]]*//p')
    test -n "$python" || { echo "{{ MKDOCS }} has no interpreter in its shebang." >&2; exit 1; }
    $python scripts/test-release.py

# Print the CHANGELOG.md section of a tag, without its heading.
changelog-section tag:
    python3 scripts/changelog-section.py "{{ tag }}"

# Draft the CHANGELOG.md section of an untagged version with an agent. Set
# RELEASE_NOTES_AGENT to use another agent CLI that reads a prompt on stdin.
release-notes tag: (_check-tag-argument "release-notes" tag)
    python3 scripts/release-notes.py "{{ tag }}" --agent "{{ RELEASE_NOTES_AGENT }}"

# Rewrite the body of a published release from CHANGELOG.md. The edit is
# public at once, so the recipe asks first. Skip the question with
# just RELEASE_NOTES_SYNC_ARGS=--yes release-notes-sync v1.4.0
release-notes-sync tag: (_check-tag-argument "release-notes-sync" tag)
    python3 scripts/release-notes-sync.py "{{ tag }}" --repo alcubie/delegator {{ RELEASE_NOTES_SYNC_ARGS }}

changelog-test:
    python3 scripts/test-changelog-section.py
    python3 scripts/test-release-notes.py
    python3 scripts/test-release-body.py
    python3 scripts/test-release-notes-sync.py

# Run only tagged TestIntegration tests. These use real agents and cost time

# and money; check compiles them without execution, while release runs them.
integration:
    @python3 scripts/test-integration.py {{ INTEGRATION_ARGS }}

# release is the gate before a release: every ordinary and integration test,

# followed by the same publish-free artifact build that a release uses.
release: check integration release-validate

# Run before tagging. Review and commit changes yourself; never modify a tag's

# source tree in the publication workflow.
release-prepare: docs
    git status --short -- {{ DOCS_REFERENCE }}
    git diff -- {{ DOCS_REFERENCE }}
    @test -z "$(git status --porcelain -- {{ DOCS_REFERENCE }})" || \
        { echo 'Review and commit the generated reference before creating a tag.'; exit 1; }

# Create and push the release tag: just release-tag v1.4.0
release-tag tag: (_check-tag-argument "release-tag" tag)
    @test -z "$(git status --porcelain)" || \
        { echo 'Commit or stash changes before creating a release tag.'; exit 1; }
    git tag -a "{{ tag }}" -m "Alcubi Delegator {{ tag }}"
    git push origin "{{ tag }}"

# Publish a release from main: just release-publish v1.4.0
[script("sh")]
release-publish tag: (_check-tag-argument "release-publish" tag)
    set -eu
    test -z "$(git status --porcelain)" || \
        { echo 'Commit or stash changes before publishing a release.' >&2; exit 1; }
    just changelog-section "{{ tag }}" >/dev/null 2>&1 || \
        { echo "CHANGELOG.md has no section for {{ tag }}. Draft it with: just release-notes {{ tag }}" >&2; exit 1; }
    branch=$(git branch --show-current)
    test "$branch" = main || \
        { echo "Releases are made from main, and the current branch is '$branch'." >&2; exit 1; }
    git fetch origin
    test "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" || \
        { echo 'HEAD must equal origin/main. Pull or push before publishing a release.' >&2; exit 1; }
    sha=$(git rev-parse HEAD)
    just release-prepare
    just check
    just release-tag "{{ tag }}"
    echo "Looking for the Release workflow run of {{ tag }}."
    run=
    for _ in 1 2 3 4 5 6 7 8 9 10 11 12; do
        run=$(gh run list --repo alcubie/delegator --workflow release.yml \
            --event push --branch "{{ tag }}" --limit 20 \
            --json databaseId,headSha --jq "map(select(.headSha == \"$sha\")) | .[0].databaseId // empty")
        test -z "$run" || break
        sleep 5
    done
    test -n "$run" || \
        { echo 'No Release workflow run found for {{ tag }}. Check Actions, then run just release-latest by hand.' >&2; exit 1; }
    echo "Waiting for run $run. It can wait for an approval of the release environment: approve it in Actions if a reviewer is required."
    gh run watch "$run" --repo alcubie/delegator --exit-status
    core="{{ tag }}"
    core="${core%%+*}"
    case "$core" in
        *-*) echo "{{ tag }} is a prerelease, so release-latest is skipped." ;;
        *) just release-latest "{{ tag }}" ;;
    esac

# Verify published assets and select the stable release for default installation.
release-latest tag: (_check-tag-argument "release-latest" tag)
    python3 scripts/release-latest.py "{{ tag }}" --repo alcubie/delegator

# Add only install.sh from a tag that contains it; never replace release assets.
[script("sh")]
release-upload-installer tag: (_check-tag-argument "release-upload-installer" tag)
    set -eu
    python3 scripts/check-release-tag.py "{{ tag }}"
    dir=$(mktemp -d "${TMPDIR:-/tmp}/delegator-installer.XXXXXX")
    trap 'rm -rf "$dir"' EXIT HUP INT TERM
    git show "{{ tag }}:install.sh" > "$dir/install.sh"
    test -s "$dir/install.sh"
    sh -n "$dir/install.sh"
    gh release upload "{{ tag }}" "$dir/install.sh" --repo alcubie/delegator
    gh release download "{{ tag }}" --pattern install.sh --dir "$dir/downloaded" --repo alcubie/delegator
    cmp "$dir/install.sh" "$dir/downloaded/install.sh"

[private]
_check-tag-argument command tag:
    @case "{{ tag }}" in v[0-9]*) ;; *) echo 'Usage: just {{ command }} v1.4.0' >&2; exit 1 ;; esac

# Build an exact tag without giving the builder publication credentials.
release-build: release-check
    {{ GORELEASER }} release --clean --skip=publish
    go run ./cmd/dg-release-check -dist dist -version "${RELEASE_TAG#v}"

# The pinned tool is invoked through the Go module cache. Both builds use

# --snapshot, which disables every publisher and requires no credentials.
release-check:
    {{ GORELEASER }} check

release-snapshot: release-check
    RELEASE_VERSION={{ SNAPSHOT_VERSION }} {{ GORELEASER }} release --snapshot --clean

release-validate: release-check
    RELEASE_VERSION={{ VALIDATION_VERSION }} {{ GORELEASER }} release --snapshot --clean
    go run ./cmd/dg-release-check -dist dist -version {{ VALIDATION_VERSION }}

watch:
    gotestsum --watch ./...

# Vet ordinary and integration tests without running paid agent tests.
#
# Cross-build cmd/dg for Windows. Do not build ./... for Windows:

# internal/testfix contains Unix-specific shell and process-group fixtures.
vet:
    go vet ./...
    go vet -tags integration ./...
    GOOS=windows go build -o /dev/null ./cmd/dg

# Run all staticcheck checks, including package comments (ST1000) and
# initialism capitalization (ST1003). Install

# honnef.co/go/tools/cmd/staticcheck to run this recipe.
lint:
    staticcheck -checks=all ./...

# Fail on a tracked Go file with a line over 120 characters. Install
# github.com/walle/lll with: go install github.com/walle/lll/...@latest
# lll exits 0 on a long line, so the recipe fails on its output.
[script("sh")]
linelength:
    set -eu
    command -v lll >/dev/null || {
        echo "lll not found: go install github.com/walle/lll/cmd/lll@v1.0.1" >&2
        exit 1
    }
    long=$(git ls-files '*.go' | lll --files --maxlength 120)
    if [ -n "$long" ]; then
        echo "$long"; exit 1
    fi

# Format Go code and update imports with golang.org/x/tools/cmd/goimports.
fmt:
    goimports -l -w .

# Report formatting errors without modifying files, suitable for commit hooks.
fmtcheck:
    @bad=$(goimports -l .); \
    if [ -n "$bad" ]; then \
        echo "goimports is needed for:"; echo "$bad"; exit 1; \
    fi

# Run tests with coverage for COVER_PKGS and enforce COVER_MIN. Coverage
# measures executed statements, not assertion quality; use it to find untested

# code.
covercheck:
    ./scripts/test-go.sh -coverprofile=coverage.out -coverpkg={{ COVER_PKGS }}
    @go tool cover -func=coverage.out | awk -v min={{ COVER_MIN }} '\
        /^total:/ { seen = 1; got = $3 + 0 } \
        END { \
            if (!seen) { print "covercheck: no total in the profile"; exit 1 } \
            if (got < min) { \
                printf "covercheck: coverage is %.1f%%, and the minimum is %d%%\n", got, min; \
                exit 1 \
            } \
            printf "covercheck: coverage is %.1f%%\n", got \
        }'

# archivecheck makes the source archive from the tracked working-tree files,
# then checks the project-policy material that every source or binary

# distribution must carry. A future binary packager must use NOTICE_FILES too.
[script("sh")]
archivecheck:
    archive=$(mktemp)
    trap 'rm -f "$archive"' EXIT HUP INT TERM
    git ls-files | tar -T - -cf "$archive"
    for file in {{ NOTICE_FILES }}; do
        if ! tar -tf "$archive" "$file" >/dev/null 2>&1; then
            echo "archivecheck: source archive has no $file"; exit 1
        fi
    done

# docs regenerates the checked-in command reference from Cobra's command tree.
# Removing the destination first also removes pages for commands that no longer
# exist. dg-docs constructs cli.Root directly; it never runs dg or opens an

# instance data directory.
docs:
    rm -rf {{ DOCS_REFERENCE }}
    go run ./cmd/dg-docs --output-dir {{ DOCS_REFERENCE }}

docs-build:
    {{ MKDOCS }} build --strict --clean

docs-serve:
    {{ MKDOCS }} serve

# docs-check uses temporary destinations so that CI neither changes the
# working tree nor leaves a built site behind. diff catches added, removed and

# changed pages before MkDocs checks navigation and links.
[script("sh")]
docs-check:
    set -eu
    generated=$(mktemp -d)
    site=$(mktemp -d)
    trap 'rm -rf "$generated" "$site"' EXIT HUP INT TERM
    go run ./cmd/dg-docs --output-dir "$generated"
    diff -ru {{ DOCS_REFERENCE }} "$generated"
    {{ MKDOCS }} build --strict --clean --site-dir "$site"

# Show statement coverage per function. Execution does not prove assertions

# checked the behavior.
cover:
    ./scripts/test-go.sh -coverprofile=coverage.out
    go tool cover -func=coverage.out

# Show line coverage in a browser: green for executed lines, red for

# unexecuted lines.
coverhtml: cover
    go tool cover -html=coverage.out -o coverage.html
    @echo "open coverage.html"

check: install-test archivecheck fmtcheck vet lint linelength covercheck docs-check analytics-contract-check release-test changelog-test
    python3 scripts/test-integration-output.py

clean:
    rm -f {{ BIN }} coverage.out coverage.html
