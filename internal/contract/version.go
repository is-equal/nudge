package contract

import (
	"fmt"
	"runtime/debug"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// The origins of a binary, as --version prints them.
const (
	OriginRelease   = "release"    // built by the release workflow, with -X main.version
	OriginGoInstall = "go install" // fetched and built by go install MODULE@VERSION
	OriginDev       = ""           // built from a checkout
)

// Describe returns the version of the binary and where it came from. version is the value of
// main.version: the release workflow sets it, and any other build keeps "dev". Only go install
// of a module version records the module's checksum, so a checkout build is never taken for it.
func Describe(version string) (string, string) {
	if version != "dev" {
		return version, OriginRelease
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return version, OriginDev
	}
	return describe(info.Main.Version, info.Main.Sum)
}

func describe(moduleVer, sum string) (string, string) {
	if v := moduleVersion(moduleVer); v != "dev" && sum != "" {
		return v, OriginGoInstall
	}
	return "dev", OriginDev
}

// VersionLine is what --version prints: the name, the version and, when known, the origin.
func VersionLine(name, version string) string {
	v, origin := Describe(version)
	if origin == OriginDev {
		return name + " " + v
	}
	return name + " " + v + " (" + origin + ")"
}

// UpdateCommand tells how to update the binary name the same way it was installed: go install
// for a go install, else the install script. want is the version to install, or "" for the
// latest release.
func UpdateCommand(name, origin, want string) string {
	if origin == OriginGoInstall {
		if want == "" {
			return "go install github.com/is-equal/nudge/cmd/" + name + "@latest"
		}
		return "go install github.com/is-equal/nudge/cmd/" + name + "@v" + want
	}
	if want == "" {
		return "the nudge install script again (see the kit's README)"
	}
	return "the nudge install script again with the version " + want + " (see the kit's README)"
}

func moduleVersion(v string) string {
	if v == "" || v == "(devel)" || module.IsPseudoVersion(v) || strings.Contains(v, "+") {
		return "dev"
	}
	return strings.TrimPrefix(v, "v")
}

// versionWarning returns, once per process, a warning that the installed server is older than
// the plugin expects. A local build ("dev") never warns.
func (s *Server) versionWarning() string {
	want, have := s.Cfg.ExpectVersion, s.Cfg.Version
	if want == "" || !Older(have, want) || !s.warned.CompareAndSwap(false, true) {
		return ""
	}
	return fmt.Sprintf("the installed %s is version %s, older than the %s that its plugin expects; tell the person to run %s, then restart the agent tool", s.Cfg.Name, have, want, UpdateCommand(s.Cfg.Name, s.Cfg.Origin, ""))
}

// Older reports whether version a is below b, both MAJOR.MINOR.PATCH without the v. A version
// that is not one, such as "dev", is never older. The pre-release part does not count, so a
// release candidate is never older than its release.
func Older(a, b string) bool {
	va, vb := semver.Canonical("v"+a), semver.Canonical("v"+b)
	if va == "" || vb == "" {
		return false
	}
	return semver.Compare(strings.SplitN(va, "-", 2)[0], strings.SplitN(vb, "-", 2)[0]) < 0
}

// OlderMinor reports whether version a is below b in its major or minor part. A patch release
// adds no interface, so it never makes an older binary too old.
func OlderMinor(a, b string) bool {
	va, vb := semver.Canonical("v"+a), semver.Canonical("v"+b)
	if va == "" || vb == "" {
		return false
	}
	return semver.Compare(semver.MajorMinor(va), semver.MajorMinor(vb)) < 0
}
