// Command check runs the checks that only the kit repository needs, with go run from the
// repository root:
//
//	go run ./scripts/check manifests         the plugin manifests agree
//	go run ./scripts/check skills            the kit's skills follow the Agent Skills spec
//	go run ./scripts/check version [--next [--notes FILE] | --write VERSION]
//	                                         the manifests carry the last released version; the
//	                                         release workflow computes and writes the next one
//
// scripts/check.sh and the release workflow run it. It is not released.
package main

import "os"

func main() {
	os.Exit(Main(os.Args[1:], os.Stdout, os.Stderr))
}
