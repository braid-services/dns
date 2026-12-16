#!/usr/bin/env bash
# Puts each bug listed below back, one at a time, with go test -overlay, and
# checks that a test of its package fails. The tree is not touched. It exits
# 0 only when every bug is caught.
#
#   scripts/bugs.sh         every bug
#   scripts/bugs.sh list    their names
#
# BUGS, a comma-separated list of names, puts only those back.
set -uo pipefail

cd "$(dirname "$0")/.." || exit 2
mode=${1:-tests}
case $mode in
tests | list) ;;
*)
  echo "usage: scripts/bugs.sh [list]" >&2
  exit 2
  ;;
esac
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failures=0
ran=0

fail() {
  echo "FAIL $*"
  failures=$((failures + 1))
}

# bug <name> <file> <old> <new>: the file with its one <old> made <new> must
# build, and a test of its package must fail.
bug() {
  local name=$1 file=$2
  if [ "$mode" = list ]; then
    echo "$name"
    return
  fi
  [[ -z ${BUGS:-} || ,$BUGS, == *,$name,* ]] || return 0
  ran=$((ran + 1))
  if ! OLD=$3 NEW=$4 perl -0777 -pe '$n = s/\Q$ENV{OLD}\E/$ENV{NEW}/g; END { exit($n != 1) }' "$file" >"$tmp/bug.go"; then
    fail "$name: $file does not have the code it changes, once"
    return
  fi
  printf '{"Replace": {"%s": "%s"}}' "$PWD/$file" "$tmp/bug.go" >"$tmp/overlay.json"
  if ! go test -overlay "$tmp/overlay.json" -run '^$' . >"$tmp/out" 2>&1; then
    fail "$name: does not build"
    cat "$tmp/out"
  elif go test -overlay "$tmp/overlay.json" -count=1 -timeout 60s . >"$tmp/out" 2>&1; then
    fail "$name: no test fails"
  else
    echo "ok   $name: $(grep -oE '^--- FAIL: \w+' "$tmp/out" | cut -d' ' -f3 | sort -u | paste -sd, - | cut -c1-100)"
  fi
}

bug goneAfterTwoAnswers dns.go \
  'misses: 60' \
  'misses: 2'
bug bothFamiliesListed dns.go \
  'r.LookupNetIP(ctx, network, host)' \
  'r.LookupNetIP(ctx, "ip4", host)'
bug mappedAddressesKept dns.go \
  'addr.Unmap().String()' \
  'addr.String()'

if [ "$mode" = tests ]; then
  [ "$ran" -gt 0 ] || fail "no bug is named $BUGS"
  echo "$ran bugs, $failures failures"
fi
[ "$failures" -eq 0 ]
