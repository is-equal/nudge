package fsops

import (
	"encoding/base64"
	"strconv"
	"strings"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

// A cursor is the number of results already returned, wrapped so that agents treat it as opaque.
func encodeCursor(n int) string {
	return base64.RawURLEncoding.EncodeToString([]byte("n" + strconv.Itoa(n)))
}

func decodeCursor(c string) (int, *contract.Error) {
	if c == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(c)
	n, err2 := strconv.Atoi(strings.TrimPrefix(string(raw), "n"))
	if err != nil || err2 != nil || n < 0 {
		return 0, contract.Errorf(contract.InvalidArgument, "cursor is not valid; use the next_cursor of the previous response")
	}
	return n, nil
}
