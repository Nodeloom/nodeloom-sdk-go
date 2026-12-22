#!/usr/bin/env bash
# Checks the hand-written release notes for a version: release-notes/<version>.md.
# They are shown on the GitHub release.
set -euo pipefail
version="${1:?usage: check-release-notes.sh <version>}"
file="$(dirname "$0")/../release-notes/${version}.md"
fail() { echo "release-notes/${version}.md: $1" >&2; exit 1; }
[[ -f "$file" ]] || fail "missing. Write the notes for ${version} before releasing it."
[[ -n "$(tr -d '[:space:]' < "$file")" ]] || fail "is empty."
grep -q '^- ' "$file" || fail "needs at least one change as a line starting with '- '."
if grep -nE 'Merge pull request|Merge branch|https://github\.com/[^ ]*/pull/|^#|\*\*' "$file" >&2; then
  fail "has commit titles, PR links or Markdown headings and bold, which show up as raw text to customers."
fi
if grep -n '—' "$file" >&2; then fail "uses an em dash. Use a period or a comma."; fi
echo "release-notes/${version}.md is ready."
