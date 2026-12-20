#!/usr/bin/env bash
# Runs the Go checks under _proofs/checks, or those under the given directories.
#
# Each check is a Go test file whose first line names the package it runs in:
#
#   //proof:target internal/engine
#
# The file is overlaid into that package with `go test -overlay`, so it can
# reach unexported identifiers without living next to the code. Only tests
# named TestProof* are run.
#
# Usage: _proofs/run.sh [directory...]
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
checks="${root}/_proofs/checks"

if [[ $# -eq 0 ]]; then
	set -- "${checks}"
fi

dirs=()
for dir in "$@"; do
	dirs+=("$(realpath "${dir}")")
done

overlay="$(mktemp "${TMPDIR:-/tmp}/proofs-overlay.XXXXXX.json")"
trap 'rm -f "${overlay}"' EXIT

declare -A targets=()
entries=()

while IFS= read -r -d '' file; do
	target="$(sed -n '1s|^//proof:target[[:space:]]*||p' "${file}")"
	if [[ -z "${target}" ]]; then
		echo "${file#"${root}/"}: first line must be //proof:target <package dir>" >&2
		exit 1
	fi

	relative="${file#"${checks}/"}"
	name="zz_proof_$(tr '/.-' '___' <<<"${relative%_test.go}")_test.go"
	entries+=("\"${root}/${target}/${name}\": \"${file}\"")
	targets["./${target}"]=1
done < <(find "${dirs[@]}" -name '*_test.go' -print0 | sort -z)

if [[ ${#entries[@]} -eq 0 ]]; then
	echo "no checks found" >&2
	exit 1
fi

{
	printf '{"Replace": {'
	(IFS=,; printf '%s' "${entries[*]}")
	printf '}}\n'
} >"${overlay}"

cd "${root}"
go test -count=1 -overlay "${overlay}" -run '^TestProof' "${!targets[@]}"
