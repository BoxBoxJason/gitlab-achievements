#!/usr/bin/env bash
# Builds the Lean proofs and checks their imports, their Go checks and the links to them.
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

status=0

# checks/<domain>/<topic> of Proofs/<Domain>/<Topic>.lean.
check_dir() {
	sed -E 's|^_proofs/Proofs/|_proofs/checks/|; s|\.lean$||; s|([a-z0-9])([A-Z])|\1-\2|g' <<<"$1" | tr '[:upper:]' '[:lower:]'
}

for file in $(find _proofs/Proofs -name '*.lean' ! -name Data.lean); do
	module=${file#_proofs/}
	module=${module%.lean}
	grep -qx "import ${module//\//.}" _proofs/Proofs.lean || { echo "$file is not imported by _proofs/Proofs.lean" >&2; status=1; }

	# The catalog tables are tied to the code by gen instead.
	[[ $file == */Catalog/Tables.lean ]] && continue
	dir=$(check_dir "$file")
	compgen -G "$dir/*_test.go" >/dev/null || { echo "$file has no Go check in $dir" >&2; status=1; }
done

# A Go check either checks a Lean model or carries its own proof.
for dir in $(find _proofs/checks -name '*_test.go' -exec dirname {} \; | sort -u); do
	modeled=false
	for file in $(find _proofs/Proofs -name '*.lean'); do
		if [[ $(check_dir "$file") == "$dir" ]]; then
			modeled=true
		fi
	done

	if [[ $modeled == false && ! -f $dir/README.md ]]; then
		echo "$dir has neither a Lean model nor a README.md" >&2
		status=1
	fi
done

[[ $status == 0 ]]

(cd _proofs && lake build)

# Every ID in a Go doc comment is stated by the file it names.
while IFS=: read -r source _ comment; do
	path=$(grep -oE '_proofs/[A-Za-z/-]+\.(lean|md)' <<<"$comment")
	[[ -f $path ]] || { echo "$source: $path does not exist" >&2; status=1; continue; }
	for id in $(grep -oE '\b[A-Z]+(-[A-Z]+)*-[0-9]+\b' <<<"$comment"); do
		grep -qE "\*\*$id[ .]" "$path" || { echo "$source: $id is not in $path" >&2; status=1; }
	done
done < <(grep -rnE '// Proof.*_proofs/' --include='*.go' cmd internal)
[[ $status == 0 ]]
