package trace

import (
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

// pinnedTraceGoBlobSHA is the git-blob SHA-1 of trace.go at the source-pinned
// commit a79a370ee178066e3f5a163ce69f0813cb6b249c of
// 7erminal/msys_mobilization_gateway (go-common/trace).
//
// If trace.go is edited locally this test MUST fail, protecting the
// "byte-identical, source-pinned copy" guarantee.
const pinnedTraceGoBlobSHA = "c8725f302bd6676f9500202bb8d09f87b9657236"

func TestTraceCopyIsByteIdentical(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("unable to locate test file")
	}
	traceGo := filepath.Join(filepath.Dir(thisFile), "trace.go")
	data, err := os.ReadFile(traceGo)
	if err != nil {
		t.Fatalf("cannot read trace.go: %v", err)
	}
	// git blob object format: "blob <size>\0<content>"
	blob := append([]byte("blob "), append([]byte(strconv.Itoa(len(data))), 0)...)
	blob = append(blob, data...)
	sum := sha1.Sum(blob)
	got := hex.EncodeToString(sum[:])
	if got != pinnedTraceGoBlobSHA {
		t.Fatalf("trace.go has been modified: blob sha1 = %s, want %s (do not edit the vendored copy; re-copy from the pinned commit)", got, pinnedTraceGoBlobSHA)
	}
}
