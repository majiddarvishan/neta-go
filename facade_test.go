package neta

import (
	"bytes"
	"os"
	"testing"

	"github.com/majiddarvishan/neta-go/internal/facadegen"
)

// TestFacadeUpToDate fails when an exported identifier was added to, changed in
// or removed from internal/core without regenerating neta.go (go generate ./...).
func TestFacadeUpToDate(t *testing.T) {
	want, _, err := facadegen.Generate("internal/core")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("neta.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("neta.go is stale: run `go generate ./...` from the repository root")
	}
}
