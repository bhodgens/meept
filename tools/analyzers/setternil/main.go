// Command setternil runs the setternil analyzer as a standalone go-vet-style
// checker.
//
// Usage:
//
//	go run ./tools/analyzers/setternil/ ./internal/...
package main

import (
	"github.com/bhodgens/meept/tools/analyzers/setternil/setternil"
	"golang.org/x/tools/go/analysis/singlechecker"
)

func main() { singlechecker.Main(setternil.Analyzer) }
