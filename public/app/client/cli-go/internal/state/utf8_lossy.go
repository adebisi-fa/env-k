package state

// utf8Lossy reproduces Node's Buffer#toString("utf8") (WHATWG UTF-8 decode
// with U+FFFD replacement). conf 7 uses `initializationVector.toString()` as
// the PBKDF2 salt, so matching Node's replacement granularity matters: Go's
// strings.ToValidUTF8 collapses a whole invalid run into one replacement,
// while Node emits one per maximal subpart, producing a different salt and a
// failed decryption for some random IVs.
func utf8Lossy(b []byte) []byte {
	const replacement = "\uFFFD"
	out := make([]byte, 0, len(b)+len(replacement))
	repl := func() { out = append(out, replacement...) }

	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			out = append(out, c)
			i++
			continue
		}

		var n int
		lo, hi := byte(0x80), byte(0xBF)
		switch {
		case c >= 0xC2 && c <= 0xDF:
			n = 2
		case c == 0xE0:
			n = 3
			lo = 0xA0
		case c >= 0xE1 && c <= 0xEC:
			n = 3
		case c == 0xED:
			n = 3
			hi = 0x9F
		case c >= 0xEE && c <= 0xEF:
			n = 3
		case c == 0xF0:
			n = 4
			lo = 0x90
		case c >= 0xF1 && c <= 0xF3:
			n = 4
		case c == 0xF4:
			n = 4
			hi = 0x8F
		default:
			repl()
			i++
			continue
		}

		if i+1 >= len(b) || b[i+1] < lo || b[i+1] > hi {
			repl()
			i++
			continue
		}

		// Consume the longest prefix that is still a valid sequence prefix;
		// truncated or interrupted sequences become one replacement.
		advance := 2
		for j := 2; j < n; j++ {
			if i+j >= len(b) || b[i+j] < 0x80 || b[i+j] > 0xBF {
				break
			}
			advance++
		}
		if advance < n {
			repl()
			i += advance
			continue
		}
		out = append(out, b[i:i+n]...)
		i += n
	}
	return out
}
