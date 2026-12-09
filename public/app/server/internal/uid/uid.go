// Package uid generates the v4 UUIDs every write handler needs.
package uid

import (
	"crypto/rand"
	"fmt"
)

// New returns a random (v4) UUID string, matching uuid.v4().
func New() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("no randomness: " + err.Error())
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// N returns n distinct UUIDs.
func N(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = New()
	}
	return out
}
