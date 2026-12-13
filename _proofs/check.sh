#!/usr/bin/env bash
# Builds the proofs and checks their imports and links.
set -euo pipefail
cd "$(dirname "$0")/.."

export PATH="$HOME/.elan/bin:$PATH"
command -v lake >/dev/null || { echo "elan is required: https://github.com/leanprover/elan" >&2; exit 1; }

data=_proofs/Proofs/Catalog/Data.lean
before=$(sha256sum "$data")
go run ./_proofs/gen
[[ $before == "$(sha256sum "$data")" ]] || { echo "$data was stale, it is now regenerated: rerun" >&2; exit 1; }

if grep -rnwE 'sorry|admit|axiom|native_decide' _proofs/Proofs; then
	echo "proofs must not assume what they claim" >&2
	exit 1
fi

for file in $(find _proofs/Proofs -name '*.lean' ! -name Data.lean); do
	module=${file#_proofs/}
	module=${module%.lean}
	grep -qx "import ${module//\//.}" _proofs/Proofs.lean || { echo "$file is not imported by _proofs/Proofs.lean" >&2; exit 1; }
done

(cd _proofs && lake build)

# Every ID in a Go doc comment is stated by the file it names.
status=0
while IFS=: read -r source _ comment; do
	path=$(grep -oE '_proofs/[A-Za-z/]+\.lean' <<<"$comment")
	for id in $(grep -oE '\b[A-Z]+(-[A-Z]+)*-[0-9]+\b' <<<"$comment"); do
		grep -qE "\*\*$id[ .]" "$path" || { echo "$source: $id is not in $path" >&2; status=1; }
	done
done < <(grep -rnE '// Proof.*_proofs/' --include='*.go' cmd internal)
[[ $status == 0 ]]
