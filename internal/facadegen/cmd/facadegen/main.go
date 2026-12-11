// Command facadegen regenerates the root package facade neta.go from
// internal/core. Run from the repository root: go generate ./...
package main

import (
	"fmt"
	"os"

	"github.com/majiddarvishan/neta-go/v2/internal/facadegen"
)

func main() {
	src, n, err := facadegen.Generate("internal/core")
	if err != nil {
		fmt.Fprintln(os.Stderr, "facadegen:", err)
		os.Exit(1)
	}
	if err := os.WriteFile("neta.go", src, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "facadegen:", err)
		os.Exit(1)
	}
	fmt.Printf("facadegen: wrote neta.go (%d declarations)\n", n)
}
