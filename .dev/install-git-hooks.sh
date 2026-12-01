#!/usr/bin/env bash
# Installs, in this clone only, a pre-commit hook that runs
# `.dev/lint.sh pre-commit`: gofumpt -l -w on staged Go files without unstaged
# changes (stopping the commit if it rewrote any, never staging), then
# `.dev/lint.sh check --staged`. In a checkout whose lint.sh has no pre-commit
# command, the hook runs only the read-only `check --staged`. Run this script
# again to update a hook it installed earlier. With --uninstall it removes that
# hook again. It never replaces a pre-commit hook it did not install and does
# not change Git configuration, so other hooks (such as Git LFS) keep working.
set -euo pipefail

MARKER='# sqlext pre-commit hook (installed by .dev/install-git-hooks.sh)'

die() {
	printf 'install-git-hooks: %s\n' "$*" >&2
	exit 1
}

root=$(git rev-parse --show-toplevel)
cd "$root"

if hooks_path=$(git config --get core.hooksPath); then
	die "core.hooksPath is set to '$hooks_path', so Git does not run hooks from .git/hooks; add '.dev/lint.sh pre-commit' to the pre-commit hook in that directory instead"
fi

hook=$(git rev-parse --git-path hooks/pre-commit)

case "${1:-}" in
"")
	if [ -e "$hook" ] && ! grep -qF "$MARKER" "$hook"; then
		die "$hook already exists and was not installed by this script; it is unchanged. To add the check, call .dev/lint.sh pre-commit from it"
	fi
	mkdir -p "$(dirname "$hook")"
	cat >"$hook" <<EOF
#!/bin/sh
$MARKER
# Formats staged Go files with gofumpt (working tree only, never staged) and
# checks the staged Go changes for formatting and new lint issues.
script="\$(git rev-parse --show-toplevel)/.dev/lint.sh"
if [ ! -x "\$script" ]; then
	echo "pre-commit: .dev/lint.sh is not in this checkout; skipping the lint check" >&2
	exit 0
fi
if grep -qF 'pre-commit:)' "\$script"; then
	exec "\$script" pre-commit
fi
# An older lint.sh without the pre-commit command: read-only check only.
exec "\$script" check --staged
EOF
	chmod +x "$hook"
	echo "installed $hook"
	;;
--uninstall)
	if [ -f "$hook" ] && grep -qF "$MARKER" "$hook"; then
		rm "$hook"
		echo "removed $hook"
	else
		echo "no pre-commit hook from this script is installed"
	fi
	;;
*) die "usage: $0 [--uninstall]" ;;
esac
