#!/usr/bin/env bash
# Checks check-goroutines.sh on small made-up folders of Go code.
#   usage: check-goroutines-test.sh
set -u
here=$(cd "$(dirname "$0")" && pwd)
script="$here/check-goroutines.sh"
failures=0

fail() { echo "FAIL: $1" >&2; failures=$((failures + 1)); }
pass() { echo "ok: $1"; }

# folder makes a fresh folder holding one file, main.go, with the given text.
folder() {
  work=$(mktemp -d)
  printf '%s\n' "$1" > "$work/main.go"
}

expect_refused() {
  if out=$(bash "$script" "$work" 2>&1); then
    fail "$1: passed, but should fail"
  elif ! grep -q "main.go:" <<<"$out"; then
    fail "$1: failed without naming the line: $out"
  else
    pass "$1"
  fi
  rm -rf "$work"
}

expect_passed() {
  if out=$(bash "$script" "$work" 2>&1); then
    pass "$1"
  else
    fail "$1: failed, but should pass: $out"
  fi
  rm -rf "$work"
}

folder 'package p

func f() {
	go work()
}'
expect_refused "a bare go statement fails"

folder 'package p

func f() {
	// starts the work
	go func() {}()
}'
expect_refused "a comment without the marker fails"

folder 'package p

func f() {
	// uncaught:
	go work()
}'
expect_refused "a marker without a reason fails"

folder 'package p

func f() {
	// uncaught: it only waits.
	x := 1
	go work(x)
}'
expect_refused "a marker that is not right above the go statement fails"

folder 'package p

func f() { go work() }'
expect_refused "a go statement inside a line fails"

folder 'package p

func f() {
	// uncaught: it copies bytes and reads nothing of them.
	go work()
}'
expect_passed "a marker right above passes"

folder 'package p

func f() {
	// uncaught: the worker loop reads no call data; each check it
	// runs goes through the catcher.
	go work()
}'
expect_passed "a marker that runs over two lines passes"

folder 'package p

func f(c panics.Catcher) {
	c.Run("check", nil, work)
	// go is a word in a comment
}'
expect_passed "work run through the catcher passes"

work=$(mktemp -d)
printf 'package p\n\nfunc TestF() {\n\tgo work()\n}\n' > "$work/main_test.go"
expect_passed "tests are left out"

if [ "$failures" -gt 0 ]; then
  echo "$failures checks failed" >&2
  exit 1
fi
echo "all checks passed"
