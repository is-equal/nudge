package contract

import (
	"os"
	"path/filepath"
	"strings"
)

// IsGitName knows the forms that Windows and macOS disks treat as .git: another case, trailing
// dots and spaces, an NTFS alternate data stream (.git::$INDEX_ALLOCATION) and the 8.3 short
// name git~N.
func IsGitName(name string) bool {
	if i := strings.IndexByte(name, ':'); i >= 0 {
		name = name[:i]
	}
	name = strings.TrimRight(name, ". ")
	if strings.EqualFold(name, ".git") {
		return true
	}
	digits, ok := strings.CutPrefix(strings.ToLower(name), "git~")
	return ok && digits != "" && strings.Trim(digits, "0123456789") == ""
}

// LooksLikeGitDir recognizes a git directory, bare or not, the way git does (is_git_directory):
// a HEAD file and either a commondir file or the directories objects and refs. Git runs the hooks
// and config of such a directory on its next command, so a write inside one is code execution.
func LooksLikeGitDir(dir string) bool {
	isKind := func(name string, wantDir bool) bool {
		st, err := os.Stat(filepath.Join(dir, name))
		return err == nil && st.IsDir() == wantDir
	}
	return isKind("HEAD", false) && (isKind("commondir", false) || (isKind("objects", true) && isKind("refs", true)))
}
