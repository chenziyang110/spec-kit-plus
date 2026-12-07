package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoUnclaimedChangedPathsAreExactBoundedAndStillBlock(t *testing.T) {
	root, input := doFixture(t)
	if err := os.MkdirAll(filepath.Join(root, ".specify"), 0o755); err != nil {
		t.Fatal(err)
	}
	if len(input.WriteScope) != 0 || len(input.OutputScope) != 1 {
		t.Fatalf("fixture must be output-only: writes=%v outputs=%v", input.WriteScope, input.OutputScope)
	}
	session, err := doStart(root, input)
	if err != nil {
		t.Fatal(err)
	}
	last := fmt.Sprintf("other-%03d.txt", doExternalChangePathLimit)
	for i := 0; i <= doExternalChangePathLimit; i++ {
		name := fmt.Sprintf("other-%03d.txt", i)
		if err := os.WriteFile(filepath.Join(root, name), []byte("unattributed"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	v := doValidate(root, session, true)
	if v.Status != "blocked" || len(v.ChangedSourcePaths) != 0 || !v.UnclaimedChangedPathsTruncated || len(v.UnclaimedChangedPaths) != doExternalChangePathLimit {
		t.Fatalf("bad bounds or ownership on output-only validation: status=%s changed=%v unclaimed_count=%d truncated=%t", v.Status, v.ChangedSourcePaths, len(v.UnclaimedChangedPaths), v.UnclaimedChangedPathsTruncated)
	}
	for i, name := range v.UnclaimedChangedPaths {
		if want := fmt.Sprintf("other-%03d.txt", i); name != want {
			t.Fatalf("unclaimed path %d = %q, want exact workspace path %q", i, name, want)
		}
	}
	if !strings.Contains(strings.Join(v.Blockers, "; "), "unclaimed changed path: "+last) {
		t.Fatalf("path omitted from the bounded recovery projection stopped blocking: %s", last)
	}
}
