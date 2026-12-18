package fsops

import (
	"errors"
	"io"
	"io/fs"
	"os"
)

var errNotRegular = errors.New("not a regular file")

// openRead opens a file for reading and checks the open file, not the path, so a FIFO or a
// device that replaced a file cannot block a read. It returns the info with errNotRegular for
// anything else than a regular file.
func openRead(l loc) (*os.File, fs.FileInfo, error) {
	return openIn(l.root, l.rel)
}

// openIn is openRead for a path below a root, which may be a folder opened with OpenRoot.
func openIn(r *os.Root, rel string) (*os.File, fs.FileInfo, error) {
	file, err := r.OpenFile(rel, os.O_RDONLY|readFlags, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		file.Close()
		return nil, st, errNotRegular
	}
	return file, st, nil
}

func readRegular(l loc) ([]byte, error) {
	file, _, err := openRead(l)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}
