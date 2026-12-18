package fsops

import "fmt"

// unreadable collects the entries that a walk could not read, so the call can warn about them
// instead of hiding them. It keeps the count and the first few paths.
type unreadable struct {
	n     int
	first []string
}

const maxUnreadableShown = 20

func (u *unreadable) add(path string) {
	u.n++
	if len(u.first) < maxUnreadableShown {
		u.first = append(u.first, path)
	}
}

func (u *unreadable) warning() []string {
	if u.n == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%d entries could not be read and are missing from the result; first %d: %v", u.n, len(u.first), u.first)}
}
