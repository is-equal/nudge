// Command check runs the checks that only the kit repository needs, with go run from the
// repository root:
//
//	go run ./scripts/check manifests         the plugin manifests agree
//	go run ./scripts/check skills            the kit's skills follow the Agent Skills spec
//	go run ./scripts/check version [--release] [--notes FILE]
//	                                         the manifests carry the version the commits call for
//
// scripts/check.sh and the release workflow run it. It is not released.
package main

import "os"

func main() {
	os.Exit(Main(os.Args[1:], os.Stdout, os.Stderr))
}
