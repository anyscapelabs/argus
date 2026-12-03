//go:build !ios

// Package main is the iOS host project. On non-iOS builds it has no entry
// point of its own; this stub keeps `go build ./...` and `go vet ./...` from
// failing while the real main() is supplied by the tagged iOS build.
package main

func main() {}
