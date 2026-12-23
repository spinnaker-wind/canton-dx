#!/usr/bin/env bash
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
# mutate.sh DEST_DIR: make a MUTATED COPY of the vault-starter-privacy example.
#
# Role: the scripted edit of the mutation twin (M3 slice S11, M3-X4). It copies
# the example's Daml package and scenarios into the new directory DEST_DIR and
# applies the edit in mutations/inv2-borrowposition-funders-observer.recipe to
# the copy: one line, "observer funders", is inserted after the signatory line
# of BorrowPosition. The checked-in example is never changed.
#
# Then, from DEST_DIR (needs dpm, the Daml SDK, a JDK and cdx):
#   cdx test scenarios/main.scenario.yaml
# must exit exactly 1 and name invariants[1].never (invariant INV-2). Exit 2
# (a build error) would mean the mutant does not compile; that does not count.
#
# Exit codes: 0 the copy was made; 4 bad usage or an unsafe destination; 3 the
# recipe or the anchor line did not match exactly once.
set -euo pipefail

# here is the absolute directory of this script, the example directory.
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
# recipe is the file that says what to edit; it is data and is never sourced.
recipe="$here/mutations/inv2-borrowposition-funders-observer.recipe"

die() { printf 'mutate.sh: %s\n' "$1" >&2; exit "${2:-4}"; }

[[ $# -eq 1 && -n "$1" ]] || die "usage: mutate.sh DEST_DIR (a directory that does not exist yet)"
[[ -f "$recipe" ]] || die "recipe is missing" 3

# dest is the absolute path of the new directory. Its parent must exist.
dest_parent="$(cd "$(dirname "$1")" 2>/dev/null && pwd -P)" || die "the parent of DEST_DIR does not exist"
dest="$dest_parent/$(basename "$1")"
[[ ! -e "$dest" && ! -L "$dest" ]] || die "DEST_DIR already exists; choose a new name"
case "$dest/" in
  "$here"/*) die "DEST_DIR must be outside the example directory" ;;
esac

# Read the three recipe values. A value is everything after the first "=".
target="" anchor="" insert=""
while IFS= read -r line || [[ -n "$line" ]]; do
  [[ -z "$line" || "$line" == \#* ]] && continue
  key="${line%%=*}"
  val="${line#*=}"
  case "$key" in
    TARGET_FILE) target="$val" ;;
    ANCHOR_LINE) anchor="$val" ;;
    INSERT_AFTER_ANCHOR) insert="$val" ;;
    *) ;;
  esac
done < "$recipe"
[[ -n "$target" && -n "$anchor" && -n "$insert" ]] || die "recipe is missing a value" 3
[[ "$target" != /* && "$target" != *..* ]] || die "recipe target is not a safe relative path" 3

# Copy exactly the files of a Daml project; README, DESIGN and mutations stay behind.
mkdir -m 700 "$dest"
cp -p "$here/daml.yaml" "$here/.gitignore" "$dest/"
mkdir -m 700 "$dest/daml" "$dest/scenarios"
cp -p "$here"/daml/*.daml "$dest/daml/"
cp -p "$here"/scenarios/*.scenario.yaml "$dest/scenarios/"

# Apply the edit: insert after the anchor line, which must occur exactly once.
tmp="$dest/.mutate.tmp"
awk -v anchor="$anchor" -v ins="$insert" '{ print } $0 == anchor { n++; print ins } END { if (n != 1) exit 3 }' "$dest/$target" > "$tmp" \
  || { rm -f "$tmp"; die "the anchor line must occur exactly once in $target" 3; }
mv "$tmp" "$dest/$target"

printf 'mutate.sh: wrote %s\n' "$dest"
