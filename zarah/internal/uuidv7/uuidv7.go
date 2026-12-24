package uuidv7

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// ID represents a 128-bit RFC 9562 UUIDv7 identifier.
type ID [16]byte

// Zero is the nil UUIDv7 value.
var Zero ID

const (
	seqMask     = 0x0FFF
	seqSeedMask = 0x07FF
)

var defaultGenerator = NewGenerator(time.Now, rand.Reader)

// Generator produces strictly monotonic RFC 9562 UUIDv7 values.
type Generator struct {
	mu      sync.Mutex
	clock   func() time.Time
	rnd     io.Reader
	hasLast bool
	lastMS  uint64
	lastSeq uint16
}

// NewGenerator creates a Generator with injectable clock and entropy source.
func NewGenerator(clock func() time.Time, rnd io.Reader) *Generator {
	if clock == nil {
		clock = time.Now
	}
	if rnd == nil {
		rnd = rand.Reader
	}
	return &Generator{clock: clock, rnd: rnd}
}

// New generates a UUIDv7 using the package-level default Generator.
func New() (ID, error) {
	return defaultGenerator.Next()
}

// Next returns the next strictly monotonic UUIDv7 identifier.
func (g *Generator) Next() (ID, error) {
	var randBuf [10]byte
	if _, err := io.ReadFull(g.rnd, randBuf[:]); err != nil {
		return Zero, fmt.Errorf("read uuidv7 entropy: %w", err)
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	nowMS := uint64(max(g.clock().UnixMilli(), 0))
	var ms uint64
	var seq uint16

	if !g.hasLast || nowMS > g.lastMS {
		ms = nowMS
		seq = binary.BigEndian.Uint16(randBuf[0:2]) & seqSeedMask
		g.hasLast = true
	} else {
		ms = g.lastMS
		seq = g.lastSeq + 1
		if seq > seqMask {
			ms++
			seq = 0
		}
	}
	g.lastMS = ms
	g.lastSeq = seq

	var id ID
	id[0] = byte(ms >> 40)
	id[1] = byte(ms >> 32)
	id[2] = byte(ms >> 24)
	id[3] = byte(ms >> 16)
	id[4] = byte(ms >> 8)
	id[5] = byte(ms)

	id[6] = 0x70 | byte((seq>>8)&0x0F)
	id[7] = byte(seq & 0xFF)

	copy(id[8:16], randBuf[2:10])
	id[8] = (id[8] & 0x3F) | 0x80 // RFC 9562 variant 0b10
	return id, nil
}

// Parse parses a 36-character hyphenated RFC 9562 UUIDv7 string (case-insensitive).
func Parse(s string) (ID, error) {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return Zero, fmt.Errorf("invalid uuidv7 %q", s)
	}

	compact := s[0:8] + s[9:13] + s[14:18] + s[19:23] + s[24:36]
	raw, err := hex.DecodeString(compact)
	if err != nil || len(raw) != 16 {
		return Zero, fmt.Errorf("invalid uuidv7 %q", s)
	}

	var id ID
	copy(id[:], raw)

	version := (id[6] >> 4) & 0x0F
	variant := (id[8] >> 6) & 0x03
	if version != 7 || variant != 0x02 {
		return Zero, fmt.Errorf("invalid uuidv7 %q", s)
	}
	return id, nil
}

// String formats the UUIDv7 in canonical lowercase hyphenated RFC 9562 format.
func (id ID) String() string {
	var buf [36]byte
	h := hex.EncodeToString(id[:])
	copy(buf[0:8], h[0:8])
	buf[8] = '-'
	copy(buf[9:13], h[8:12])
	buf[13] = '-'
	copy(buf[14:18], h[12:16])
	buf[18] = '-'
	copy(buf[19:23], h[16:20])
	buf[23] = '-'
	copy(buf[24:36], h[20:32])
	return strings.ToLower(string(buf[:]))
}

// Time extracts the UTC millisecond timestamp encoded in bits 0..47.
func (id ID) Time() time.Time {
	ms := uint64(id[0])<<40 |
		uint64(id[1])<<32 |
		uint64(id[2])<<24 |
		uint64(id[3])<<16 |
		uint64(id[4])<<8 |
		uint64(id[5])
	return time.UnixMilli(int64(ms)).UTC()
}

// IsZero reports whether id equals Zero.
func (id ID) IsZero() bool {
	return id == Zero
}

// Compare performs lexicographical byte comparison (equivalent to string and time order).
func Compare(a, b ID) int {
	return bytes.Compare(a[:], b[:])
}
