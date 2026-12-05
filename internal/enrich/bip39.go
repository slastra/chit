package enrich

import (
	"crypto/sha256"
	_ "embed"
	"strings"
	"sync"
)

//go:embed bip39_english.txt
var bip39Raw string

var bip39Index = sync.OnceValue(func() map[string]int {
	lines := strings.Split(strings.TrimSpace(bip39Raw), "\n")
	m := make(map[string]int, len(lines))
	for i, w := range lines {
		w = strings.TrimSpace(w)
		if w != "" {
			m[w] = i
		}
	}
	return m
})

// hasBIP39SeedPhrase checks whether a single text field contains 12 or 24
// consecutive BIP39 English words whose 11-bit encoding passes the BIP39
// SHA-256 checksum. Checking one text field at a time plus the real checksum
// prevents ordinary word lists (like a 12-item grocery list) from matching.
func hasBIP39SeedPhrase(text string) bool {
	idxMap := bip39Index()
	if len(idxMap) != 2048 {
		return false
	}
	words := extractBIP39Tokens(text)
	if len(words) < 12 {
		return false
	}

	// Build parallel slice of word indices (-1 when not a BIP39 word).
	indices := make([]int, len(words))
	for i, w := range words {
		if idx, ok := idxMap[w]; ok {
			indices[i] = idx
		} else {
			indices[i] = -1
		}
	}

	// Slide over maximal contiguous runs of valid BIP39 words.
	for i := 0; i < len(indices); {
		if indices[i] < 0 {
			i++
			continue
		}
		j := i
		for j < len(indices) && indices[j] >= 0 {
			j++
		}
		run := indices[i:j]
		for _, length := range []int{24, 12} {
			if len(run) < length {
				continue
			}
			for start := 0; start+length <= len(run); start++ {
				if validBIP39Checksum(run[start : start+length]) {
					return true
				}
			}
		}
		i = j
	}
	return false
}

// extractBIP39Tokens splits text into lowercase word tokens, dropping optional
// numbered-list markers like "1." or "12)" so numbered seed phrases inside one
// note body are still detected while preserving run boundaries on punctuation.
func extractBIP39Tokens(text string) []string {
	fields := strings.Fields(text)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		// Drop standalone list numbering ("1.", "12)", "#3") without breaking a run.
		if isListNumber(f) {
			continue
		}
		// Strip leading/trailing commas or semicolons; keep other words intact.
		clean := strings.Trim(f, ",;")
		if clean == "" {
			continue
		}
		out = append(out, strings.ToLower(clean))
	}
	return out
}

func isListNumber(tok string) bool {
	s := strings.TrimPrefix(tok, "#")
	s = strings.TrimRight(s, ".)]:-")
	if len(s) == 0 || len(s) > 2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// validBIP39Checksum verifies the standard BIP39 entropy + SHA-256 checksum
// for a 12-word (128-bit entropy + 4-bit checksum) or 24-word (256-bit entropy
// + 8-bit checksum) sequence of 11-bit indices.
func validBIP39Checksum(indices []int) bool {
	var entropyBytes, checksumBits int
	switch len(indices) {
	case 12:
		entropyBytes, checksumBits = 16, 4
	case 24:
		entropyBytes, checksumBits = 32, 8
	default:
		return false
	}

	// Pack N * 11 bits big-endian into a byte buffer.
	totalBits := len(indices) * 11
	buf := make([]byte, (totalBits+7)/8)
	bitPos := 0
	for _, val := range indices {
		for b := 10; b >= 0; b-- {
			if (val>>b)&1 == 1 {
				buf[bitPos/8] |= 1 << (7 - (bitPos % 8))
			}
			bitPos++
		}
	}

	sum := sha256.Sum256(buf[:entropyBytes])
	want := sum[0] >> (8 - checksumBits)
	got := buf[entropyBytes] >> (8 - checksumBits)
	return got == want
}
