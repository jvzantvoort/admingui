// Package runner launches and supervises task runs (docs/DESIGN.md section 7).
package runner

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// RunID is a UUIDv7 (RFC 9562) identifying one task run. Its first 48 bits are a
// millisecond timestamp, so run directories sort by start time.
type RunID [16]byte

// NewRunID returns a new UUIDv7 for the given time.
func NewRunID(now time.Time) (RunID, error) {
	var id RunID
	if _, err := rand.Read(id[6:]); err != nil {
		return RunID{}, fmt.Errorf("runner: generate run id: %w", err)
	}
	ms := uint64(now.UnixMilli())
	for i := range 6 {
		id[i] = byte(ms >> (8 * (5 - i)))
	}
	id[6] = (id[6] & 0x0f) | 0x70 // version 7
	id[8] = (id[8] & 0x3f) | 0x80 // RFC 9562 variant
	return id, nil
}

// ParseRunID parses the canonical 36-character form.
func ParseRunID(s string) (RunID, error) {
	var id RunID
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return id, errors.New("runner: invalid run id")
	}
	h := s[0:8] + s[9:13] + s[14:18] + s[19:23] + s[24:36]
	if _, err := hex.Decode(id[:], []byte(h)); err != nil {
		return RunID{}, fmt.Errorf("runner: invalid run id: %w", err)
	}
	return id, nil
}

// String returns the canonical form, e.g. 0193f2a8-5c1e-7b3a-9f00-2d1e8a7c4b10.
func (id RunID) String() string {
	h := hex.EncodeToString(id[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// TraceID returns the id as a 32-digit hex W3C/OTLP trace id.
func (id RunID) TraceID() string { return hex.EncodeToString(id[:]) }

// Short returns the first 8 hex digits, used in artifact directory names.
func (id RunID) Short() string { return hex.EncodeToString(id[:4]) }

// Time returns the timestamp embedded in the id.
func (id RunID) Time() time.Time {
	var ms uint64
	for i := range 6 {
		ms = ms<<8 | uint64(id[i])
	}
	return time.UnixMilli(int64(ms))
}
