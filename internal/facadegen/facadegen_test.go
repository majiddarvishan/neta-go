package facadegen

import (
	"bytes"
	"os"
	"testing"
)

// TestFacadeUpToDate fails when an exported identifier was added to, changed in
// or removed from internal/gofirst, or package_doc.txt was edited, without
// regenerating the root neta.go (go generate ./... from the repository root).
func TestFacadeUpToDate(t *testing.T) {
	want, _, err := Generate("../gofirst")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../neta.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("neta.go is stale: run `go generate ./...` from the repository root")
	}
}
