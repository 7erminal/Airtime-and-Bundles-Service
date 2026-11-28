package test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// These are the SHA-256 digests of the byte-identical copy of
// github.com/msys/go-common/trace pinned at commit
// a79a370ee178066e3f5a163ce69f0813cb6b249c.
//
// If anyone edits the copied source locally, the digests below will no longer
// match and this test fails. That is intentional: the shared module must only be
// changed upstream. To refresh after a legitimate upstream bump, recompute the
// digests with `sha256sum go-common/trace/trace.go go-common/trace/trace_test.go`.
var pinnedDigests = map[string]string{
	"go-common/trace/trace.go":      "f0b64d94455e6987b27c5128c297faa3d348881738c156b4d3668e417c19035b",
	"go-common/trace/trace_test.go": "240d88110b538ee6ab755b580c8dad18a96086bfb6ba4977c21d58a2cfeb2433",
}

func TestTraceCopyUnmodified(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot determine test file location")
	}
	// this file lives in tests/; the repo root is one directory up.
	root := filepath.Dir(filepath.Dir(thisFile))
	for rel, want := range pinnedDigests {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read pinned file %s: %v", rel, err)
		}
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if got != want {
			t.Fatalf("pinned file %s has been modified (digest %s != expected %s); "+
				"do not edit the shared module locally - change it upstream and refresh the pin",
				rel, got, want)
		}
	}
}
