// Command mapany runs the mapany analyzer as a standalone go-vet-style
// checker.
//
// Usage:
//
//	go run ./tools/analyzers/mapany/ ./...
package main

import (
	"github.com/bhodgens/meept/tools/analyzers/mapany/mapany"
	"golang.org/x/tools/go/analysis/singlechecker"
)

func main() { singlechecker.Main(mapany.Analyzer) }
