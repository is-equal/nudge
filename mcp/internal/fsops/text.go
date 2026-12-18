package fsops

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

const sniffBytes = 8 << 10

// looksText reports whether the start of a file is text: valid UTF-8 and no NUL byte. A multi-byte
// character cut by the end of the sample does not count as invalid.
func looksText(sample []byte, cut bool) bool {
	if bytes.IndexByte(sample, 0) >= 0 {
		return false
	}
	if cut {
		for i := 0; i < utf8.UTFMax-1 && len(sample) > 0 && !utf8.Valid(sample); i++ {
			sample = sample[:len(sample)-1]
		}
	}
	return utf8.Valid(sample)
}

func sha(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// scanLines splits keeping the line terminator, so joined lines give back the exact text.
func scanLines(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i+1], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func newLineScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	sc.Split(scanLines)
	return sc
}

// cutRunes shortens s to at most n runes.
func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// cutBytes shortens s to at most n bytes without splitting a character.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func hashFile(l loc) (string, error) {
	file, _, err := openRead(l)
	if err != nil {
		return "", err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// hasher hashes files for one call. It stops when the call's context ends and when the call has
// hashed more bytes than its budget, so a tool over a large tree cannot run for minutes.
type hasher struct {
	ctx  context.Context
	left int64
}

// newHasher gives a call the budget of maxHashFactor times the file limit, 128 MiB by default.
func (f *server) newHasher(ctx context.Context) *hasher {
	return &hasher{ctx: ctx, left: f.opts.MaxFileBytes * maxHashFactor}
}

var errHashBudget = errors.New("the files to hash are over the limit of this call")

func (h *hasher) sum(l loc) (string, error) {
	if err := h.ctx.Err(); err != nil {
		return "", err
	}
	file, st, err := openRead(l)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if st.Size() > h.left {
		return "", errHashBudget
	}
	sum := sha256.New()
	buf := make([]byte, 64<<10)
	for {
		n, err := file.Read(buf)
		if h.left -= int64(n); h.left < 0 {
			return "", errHashBudget
		}
		sum.Write(buf[:n])
		if err == io.EOF {
			return hex.EncodeToString(sum.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
		if err := h.ctx.Err(); err != nil {
			return "", err
		}
	}
}

// stopsCall reports whether a hashing error must end the whole call, not just one file.
func stopsCall(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errHashBudget)
}

// jsonLen is the size of s inside a JSON string, with its escapes. The response limit is measured
// on the JSON, so every budget counts this and not the raw bytes.
func jsonLen(s string) int {
	b, _ := json.Marshal(s)
	return len(b) - 2
}

func jsonSize(v any) int {
	b, _ := json.Marshal(v)
	return len(b)
}

// fitJSON shortens s until its JSON form is at most room bytes. The second result is true when
// it had to cut.
func fitJSON(s string, room int) (string, bool) {
	if jsonLen(s) <= room {
		return s, false
	}
	for n := min(len(s), room); n > 0; n = n * 9 / 10 {
		if c := cutBytes(s, n); jsonLen(c) <= room {
			return c, true
		}
	}
	return "", true
}

// fitLines is fitJSON that ends on a whole line when it cuts.
func fitLines(s string, room int) (string, bool) {
	cut, truncated := fitJSON(s, room)
	if truncated {
		if i := strings.LastIndexByte(cut, '\n'); i >= 0 {
			cut = cut[:i+1]
		}
	}
	return cut, truncated
}
