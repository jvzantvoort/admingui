// Package watch follows files by polling, using only the standard library
// (docs/DESIGN.md section 12.2): Tailer reads lines appended to a file, and FileState
// detects that a file was replaced or changed.
package watch

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"syscall"
	"time"
)

// MaxLineLength caps a single line; longer lines are split.
const MaxLineLength = 1 << 20

// Tailer returns the complete lines appended to a file since the previous call. A
// partial last line is held back until its newline arrives. The zero value with Path
// set is ready to use. A Tailer is not safe for concurrent use.
type Tailer struct {
	Path string
	// MaxRead caps the bytes read per Poll (0: no cap), so that a large file is
	// consumed over several polls instead of in one long read.
	MaxRead int64

	offset  int64
	partial []byte
	ino     uint64
}

// Offset is the number of bytes consumed so far, including any held-back partial line.
func (t *Tailer) Offset() int64 { return t.offset }

// Poll reads new data and returns the complete lines, without their newlines. A missing
// file yields no lines. If the file was truncated or replaced, reading restarts at its
// beginning.
func (t *Tailer) Poll() ([]string, error) {
	f, err := os.Open(t.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if ino := inode(fi); fi.Size() < t.offset || (t.ino != 0 && ino != t.ino) {
		t.offset, t.partial = 0, nil
	}
	t.ino = inode(fi)
	if fi.Size() == t.offset {
		return nil, nil
	}
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return nil, err
	}
	n := fi.Size() - t.offset
	if t.MaxRead > 0 && n > t.MaxRead {
		n = t.MaxRead
	}
	data, err := io.ReadAll(io.LimitReader(f, n))
	if err != nil {
		return nil, err
	}
	t.offset += int64(len(data))

	var lines []string
	buf := append(t.partial, data...)
	for {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			break
		}
		lines = append(lines, string(bytes.TrimSuffix(buf[:i], []byte("\r"))))
		buf = buf[i+1:]
	}
	for len(buf) > MaxLineLength {
		lines = append(lines, string(buf[:MaxLineLength]))
		buf = buf[MaxLineLength:]
	}
	t.partial = append([]byte(nil), buf...)
	return lines, nil
}

// Flush returns the held-back partial line, if any, for when the writer has finished.
func (t *Tailer) Flush() (string, bool) {
	if len(t.partial) == 0 {
		return "", false
	}
	s := string(t.partial)
	t.partial = nil
	return s, true
}

// FileState remembers a file's identity, size and modification time, to notice when it
// is written or atomically replaced.
type FileState struct {
	exists bool
	ino    uint64
	size   int64
	mtime  time.Time
}

// Changed stats the file and reports whether it differs from the previous call. The
// first call reports true if the file exists.
func (s *FileState) Changed(path string) (bool, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		changed := s.exists
		*s = FileState{}
		return changed, nil
	}
	if err != nil {
		return false, err
	}
	next := FileState{exists: true, ino: inode(fi), size: fi.Size(), mtime: fi.ModTime()}
	changed := next != *s
	*s = next
	return changed, nil
}

func inode(fi fs.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}
