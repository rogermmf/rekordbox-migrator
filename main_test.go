package main

import "testing"

func TestSelftest(t *testing.T) {
	if n := selftest(); n != 0 {
		t.Fatalf("selftest reported %d failure(s)", n)
	}
}
