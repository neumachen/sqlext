#!/usr/bin/env bash
# Formatting and lint checks with the golangci-lint and gofumpt versions and
# the .golangci.yml that CI uses. See README.md, "Formatting and linting".
#
#   .dev/lint.sh check            whole repository: formatting (golangci-lint
#                                 fmt and gofumpt) plus lint, as CI
#   .dev/lint.sh check --changed  only problems in Go changes since HEAD
#                                 (staged, unstaged and untracked)
#   .dev/lint.sh check --staged   only problems in the staged change, checked on
#                                 a snapshot of the index
#   .dev/lint.sh check --gofumpt  whole repository, gofumpt only (CI's gofumpt
#                                 step)
#   .dev/lint.sh fmt              format the Go files changed since HEAD in the
#                                 working tree; never touches the index
#   .dev/lint.sh pre-commit       the pre-commit hook: gofumpt -l -w on staged
#                                 Go files without unstaged changes, stopping
#                                 the commit if it rewrote any, then
#                                 check --staged
#
# The checks only read files; only fmt and pre-commit write, and only to the
# working tree. golangci-lint compiles packages to analyse them but runs no
# tests and opens no database. Exit status: 0 clean, 1 problems found (or
# files reformatted by pre-commit), 2 usage error, 3 golangci-lint missing or
# gofumpt missing or not GOFUMPT_VERSION.
set -euo pipefail

# CI uses this version for lint and formatting: .github/workflows/code-quality.yml
# reads it from this line, so keep it in the form EXPECTED_VERSION=<x.y.z>.
EXPECTED_VERSION=2.15.0

# The gofumpt version for every gofumpt run here and in CI:
# .github/workflows/code-quality.yml installs it (mvdan.cc/gofumpt, verified
# against the Go checksum database) and reads it from this line, so keep it in
# the form GOFUMPT_VERSION=<x.y.z>. Versions format differently, so any other
# installed version is refused before anything is checked or written.
# v0.10.0 needs Go 1.25 or later to build.
GOFUMPT_VERSION=0.10.0

# Work from the physical path: golangci-lint matches issues to changed lines
# by absolute path, and a symlinked path (such as /tmp on macOS) would make
# every issue look unrelated to the change.
root=$(cd "$(git rev-parse --show-toplevel)" && pwd -P)
cd "$root"

die() {
	printf 'lint: %s\n' "$*" >&2
	exit 2
}

require_linter() {
	if ! command -v golangci-lint >/dev/null 2>&1; then
		cat >&2 <<EOF
lint: golangci-lint is not on PATH. CI uses v$EXPECTED_VERSION; install it, for example:
  go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v$EXPECTED_VERSION
EOF
		exit 3
	fi
	local version
	version=$(golangci-lint version --short 2>/dev/null || true)
	if [ "${version#v}" != "$EXPECTED_VERSION" ]; then
		printf 'lint: warning: golangci-lint %s is installed, CI uses %s; results may differ\n' \
			"${version:-(unknown)}" "$EXPECTED_VERSION" >&2
	fi
}

require_gofumpt() {
	if ! command -v gofumpt >/dev/null 2>&1; then
		cat >&2 <<EOF
lint: gofumpt is not on PATH. This repository uses v$GOFUMPT_VERSION (it needs Go 1.25 or later); install it, for example:
  go install mvdan.cc/gofumpt@v$GOFUMPT_VERSION
EOF
		exit 3
	fi
	local version
	version=$(gofumpt --version 2>/dev/null || true)
	version=${version%% *}
	if [ "$version" != "v$GOFUMPT_VERSION" ]; then
		cat >&2 <<EOF
lint: gofumpt ${version:-(unknown version)} is on PATH, but this repository and CI use v$GOFUMPT_VERSION.
  Other versions format differently, so nothing was checked or written. Put
  v$GOFUMPT_VERSION first on PATH, for example:
  go install mvdan.cc/gofumpt@v$GOFUMPT_VERSION
EOF
		exit 3
	fi
}

# All lists of paths below are NUL-separated, so any file name works.

# Go files changed since HEAD: staged, unstaged and untracked, excluding deletions.
changed_go_files() {
	{
		if git rev-parse --verify --quiet HEAD >/dev/null; then
			git diff --name-only -z --diff-filter=ACMR HEAD -- '*.go'
		else
			git diff --cached --name-only -z --diff-filter=ACMR -- '*.go'
		fi
		git ls-files -z --others --exclude-standard -- '*.go'
	} | sort -zu
}

staged_go_files() { git diff --cached --name-only -z --diff-filter=ACMR -- '*.go'; }

# Tracked and untracked (not ignored) Go files in the working tree.
all_go_files() { git ls-files -z --cached --others --exclude-standard -- '*.go'; }

# Files whose working tree copy differs from the index (unstaged changes).
unstaged_files() { git diff --name-only -z --no-ext-diff; }

# gofumpt_path PATH: whether gofumpt checks PATH. Like `./...`, golangci-lint
# fmt and gofumpt's own directory walk, it skips vendor and testdata
# directories and directories (or files) starting with "." and directories
# starting with "_". gofumpt itself applies only gofmt's rules to generated
# files.
gofumpt_path() {
	case "/$1" in
	*/vendor/* | */testdata/* | */.* | */_*/*) return 1 ;;
	esac
	return 0
}

# contains WORD [ITEM...]: whether WORD is one of the ITEMs.
contains() {
	local word=$1 item
	shift
	for item in "$@"; do
		[ "$item" = "$word" ] && return 0
	done
	return 1
}

# check_gofumpt [--staged] FILE... lists the files gofumpt would change,
# without writing, and fails if it lists any or cannot format one (for example
# a syntax error). --staged marks a run on the index snapshot: listed files
# that also have unstaged changes, which pre-commit does not rewrite, get
# instructions for formatting them by hand.
check_gofumpt() {
	local what=files
	if [ "${1:-}" = --staged ]; then
		what='staged version of the files'
		shift
	fi
	[ "$#" -gt 0 ] || return 0
	local listed
	if ! listed=$(gofumpt -l -- "$@"); then
		[ -z "$listed" ] || printf '%s\n' "$listed"
		printf 'lint: gofumpt failed on the %s; see the errors above\n' "$what" >&2
		return 1
	fi
	[ -n "$listed" ] || return 0
	printf '%s\n' "$listed"
	printf 'lint: gofumpt formatting differs in the %s above\n' "$what" >&2
	[ "$what" = files ] || explain_partially_staged "$listed"
	printf 'lint: run .dev/lint.sh fmt (or gofumpt -w FILE), review, then stage the result\n' >&2
	return 1
}

# explain_partially_staged LISTED: for those of the newline-separated LISTED
# files that also have unstaged changes, explains how to format them.
explain_partially_staged() {
	local unstaged=() partial=() file
	while IFS= read -r -d '' file; do unstaged+=("$file"); done < <(cd "$root" && unstaged_files)
	while IFS= read -r file; do
		if contains "$file" ${unstaged[@]+"${unstaged[@]}"}; then partial+=("$file"); fi
	done <<<"$1"
	[ "${#partial[@]}" -gt 0 ] || return 0
	{
		echo "lint: these files also have unstaged changes, so the pre-commit hook does not format them:"
		printf '  %s\n' "${partial[@]}"
		echo "  Formatting the working tree copy also formats your unstaged edits: run gofumpt -w on"
		echo "  them, review with git diff, stage what belongs in this commit (git add -p), then commit"
		echo "  again."
	} >&2
}

# check_gofumpt_all checks every Go file in the working tree that gofumpt
# applies to.
check_gofumpt_all() {
	local files=() file
	while IFS= read -r -d '' file; do
		# Skip tracked files deleted in the working tree.
		if gofumpt_path "$file" && [ -f "$file" ]; then files+=("$file"); fi
	done < <(all_go_files)
	check_gofumpt ${files[@]+"${files[@]}"}
}

# check_format FILE... reports formatting differences without writing.
check_format() {
	[ "$#" -gt 0 ] || return 0
	local diff
	diff=$(golangci-lint fmt --diff "$@" 2>&1) && return 0
	printf '%s\n' "$diff"
	printf 'lint: formatting differs in the files above; run .dev/lint.sh fmt, review, then stage the result\n' >&2
	return 1
}

# check_lint ARGS... runs the linters; ARGS select new issues where wanted.
check_lint() {
	golangci-lint run "$@" ./... && return 0
	printf 'lint: golangci-lint reported the issues above\n' >&2
	return 1
}

check_all() {
	local status=0
	golangci-lint fmt --diff ./... || {
		status=1
		printf 'lint: formatting differs in the files above; run golangci-lint fmt or .dev/lint.sh fmt\n' >&2
	}
	check_gofumpt_all || status=1
	check_lint || status=1
	return "$status"
}

check_changed() {
	local files=() fumpt=() file
	while IFS= read -r -d '' file; do
		files+=("$file")
		if gofumpt_path "$file"; then fumpt+=("$file"); fi
	done < <(changed_go_files)
	if [ "${#files[@]}" -eq 0 ]; then
		echo "lint: no changed Go files since HEAD" >&2
		return 0
	fi
	require_linter
	require_gofumpt
	local status=0
	check_format "${files[@]}" || status=1
	check_gofumpt ${fumpt[@]+"${fumpt[@]}"} || status=1
	if git rev-parse --verify --quiet HEAD >/dev/null; then
		check_lint --new-from-rev=HEAD || status=1
	else
		check_lint || status=1
	fi
	return "$status"
}

check_staged() {
	local files=() fumpt=() file
	while IFS= read -r -d '' file; do
		files+=("$file")
		if gofumpt_path "$file"; then fumpt+=("$file"); fi
	done < <(staged_go_files)
	if [ "${#files[@]}" -eq 0 ]; then
		echo "lint: no staged Go changes" >&2
		return 0
	fi
	require_linter
	require_gofumpt

	# Check exactly what will be committed: a copy of the index, so unstaged
	# edits neither hide nor cause problems. The working tree is not touched.
	# The copy lives at a stable per-user, per-repository path with its own
	# golangci-lint cache: the cache reuses results across directories, so
	# results cached for another copy would carry paths that do not match the
	# change and new issues would be filtered out.
	local tmp base snapshot patch
	tmp=$(cd "${TMPDIR:-/tmp}" && pwd -P)
	base="$tmp/sqlext-lint-$(id -u)-$(printf '%s' "$root" | cksum | cut -d' ' -f1)"
	mkdir -p "$base"
	chmod 700 "$base"
	if ! mkdir "$base/lock" 2>/dev/null; then
		printf 'lint: another staged check is running (remove %s if it is stale)\n' "$base/lock" >&2
		return 1
	fi
	snapshot="$base/index"
	patch="$base/staged.patch"
	# shellcheck disable=SC2064 # expand the paths now
	trap "rm -rf '$snapshot' '$patch'; rmdir '$base/lock'" EXIT
	rm -rf "$snapshot"
	mkdir "$snapshot"
	git checkout-index --all --prefix="$snapshot/"
	git diff --cached --no-color --no-ext-diff >"$patch"
	# vendor/ is ignored by git but used for offline builds; share it.
	if [ -d vendor ] && [ ! -e "$snapshot/vendor" ]; then
		ln -s "$root/vendor" "$snapshot/vendor"
	fi

	local status=0
	(cd "$snapshot" && check_format "${files[@]}") || status=1
	(cd "$snapshot" && check_gofumpt --staged ${fumpt[@]+"${fumpt[@]}"}) || status=1
	(cd "$snapshot" && GOLANGCI_LINT_CACHE="$base/cache" check_lint --new-from-patch="$patch") || status=1
	return "$status"
}

format_changed() {
	local files=() fumpt=() file
	while IFS= read -r -d '' file; do
		files+=("$file")
		if gofumpt_path "$file"; then fumpt+=("$file"); fi
	done < <(changed_go_files)
	if [ "${#files[@]}" -eq 0 ]; then
		echo "lint: no changed Go files to format" >&2
		return 0
	fi
	require_linter
	require_gofumpt
	golangci-lint fmt "${files[@]}"
	if [ "${#fumpt[@]}" -gt 0 ]; then
		gofumpt -w -- "${fumpt[@]}"
	fi
	echo "lint: formatted ${#files[@]} changed Go file(s) in the working tree; nothing was staged" >&2
}

# pre_commit formats with gofumpt -l -w the staged Go files whose working tree
# copy matches the index, so no unstaged edit is touched. It never stages: if
# gofumpt rewrote a file, the commit stops so the change can be reviewed and
# staged. Staged files with unstaged changes (partially staged) and symlinks
# are not written; check --staged then rejects them if their staged version
# is not formatted. Otherwise it runs check --staged.
pre_commit() {
	local fumpt=() file
	while IFS= read -r -d '' file; do
		if gofumpt_path "$file"; then fumpt+=("$file"); fi
	done < <(staged_go_files)
	if [ "${#fumpt[@]}" -gt 0 ]; then
		require_gofumpt
		local unstaged=() clean=() written
		while IFS= read -r -d '' file; do unstaged+=("$file"); done < <(unstaged_files)
		for file in "${fumpt[@]}"; do
			if contains "$file" ${unstaged[@]+"${unstaged[@]}"}; then continue; fi
			if [ -f "$file" ] && [ ! -L "$file" ]; then clean+=("$file"); fi
		done
		if [ "${#clean[@]}" -gt 0 ]; then
			if ! written=$(gofumpt -l -w -- "${clean[@]}"); then
				[ -z "$written" ] || printf '%s\n' "$written"
				printf 'lint: gofumpt failed; see the errors above\n' >&2
				return 1
			fi
			if [ -n "$written" ]; then
				printf '%s\n' "$written"
				cat >&2 <<'MSG'
lint: gofumpt reformatted the staged files above in the working tree. Nothing was
  staged and the commit was stopped. Review the change (git diff), stage it
  (git add FILE) and commit again.
MSG
				return 1
			fi
		fi
	fi
	check_staged
}

command=${1:-check}
scope=${2:-}
# .dev/install-git-hooks.sh looks for the "pre-commit:)" pattern below to tell
# whether this checkout's lint.sh has the pre-commit command.
case "$command:$scope" in
check:)
	require_linter
	require_gofumpt
	check_all
	;;
check:--changed)
	check_changed
	;;
check:--staged)
	check_staged
	;;
check:--gofumpt)
	require_gofumpt
	check_gofumpt_all
	;;
fmt:)
	format_changed
	;;
pre-commit:)
	pre_commit
	;;
*) die "usage: $0 check [--changed|--staged|--gofumpt] | fmt | pre-commit" ;;
esac
