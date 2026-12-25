#!/bin/sh
# Collect copyright/license files for the exact Go modules linked into a binary.
# Run from the module root, using the same Go toolchain that built the binary.
set -eu

binary=${1:?path to the compiled binary}
out=${2:?new output directory}
mkdir "$out"
info=$(mktemp)
trap 'rm -f "$info"' EXIT HUP INT TERM
go version -m "$binary" > "$info"

# A replacement may point at different source/license material. Reject it
# rather than attributing the original module's license to a replacement.
awk '$1 == "=>" { bad=1 } $1 == "dep" { if (NF < 3) bad=1; else print $2, $3 } END { if (bad) exit 1 }' \
    "$info" > "$out/modules.txt"
test -s "$out/modules.txt"

copy_notices() {
    src=$1
    dest=$2
    mkdir -p "$dest"
    found=false
    for file in "$src"/LICENSE* "$src"/COPYING* "$src"/NOTICE* "$src"/PATENTS*; do
        [ -f "$file" ] || continue
        [ -s "$file" ] || { echo "Empty license/notice file: $file" >&2; exit 1; }
        cp "$file" "$dest/"
        case "${file##*/}" in LICENSE*|COPYING*) found=true ;; esac
    done
    if [ "$found" != true ]; then
        echo "No root license or copying file in $src" >&2
        exit 1
    fi
}

copy_nested_notices() {
    # Preserve notices shipped with subpackages (including the stdlib's
    # vendored packages) without copying source code itself.
    [ -d "$1" ] || return 1
    find "$1" -mindepth 2 -type f \( -name 'LICENSE*' -o -name 'COPYING*' -o -name 'NOTICE*' -o -name 'PATENTS*' \) \
        -exec sh -c '
            root=$1
            dest=$2
            shift 2
            for file do
                relative=${file#"$root"/}
                target="$dest/$relative"
                mkdir -p "$(dirname "$target")"
                cp "$file" "$target" || exit 1
            done
        ' sh "$1" "$2" {} +
}

go_version=$(go env GOVERSION)
test "$(awk 'NR == 1 { print $NF }' "$info")" = "$go_version"
printf 'go %s\n' "$go_version" > "$out/manifest.txt"
goroot=$(go env GOROOT)
copy_notices "$goroot" "$out/go"
copy_nested_notices "$goroot/src" "$out/go/src"
while read -r module version; do
    dir=$(go list -m -f '{{.Dir}}' "$module")
    [ -n "$dir" ] && [ -d "$dir" ] || { echo "Module source missing: $module" >&2; exit 1; }
    actual_version=$(go list -m -f '{{.Version}}' "$module")
    test "$actual_version" = "$version"
    copy_notices "$dir" "$out/$module"
    copy_nested_notices "$dir" "$out/$module"
    printf '%s %s\n' "$module" "$version" >> "$out/manifest.txt"
done < "$out/modules.txt"
rm "$out/modules.txt"
