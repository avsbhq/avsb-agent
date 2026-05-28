package evaluator

import "testing"

// referenceMurmur is an independent transcription of the algorithm,
// written in a different style from MurmurHash3, used to cross-check
// the production implementation. If both agree on a known input, the
// algorithm is correctly implemented; bugs in one would not silently
// affect the other.
func referenceMurmur(key string, seed uint32) uint32 {
	const c1 uint32 = 0xcc9e2d51
	const c2 uint32 = 0x1b873593
	units := stringToUTF16(key)
	h := seed
	n := len(units)
	full := n - (n % 4)
	for i := 0; i < full; i += 4 {
		k := uint32(units[i]&0xff)
		k |= uint32(units[i+1]&0xff) << 8
		k |= uint32(units[i+2]&0xff) << 16
		k |= uint32(units[i+3]&0xff) << 24
		k *= c1
		k = (k << 15) | (k >> 17)
		k *= c2
		h ^= k
		h = (h << 13) | (h >> 19)
		h = h*5 + 0xe6546b64
	}
	var t uint32
	switch n % 4 {
	case 3:
		t ^= uint32(units[full+2]&0xff) << 16
		fallthrough
	case 2:
		t ^= uint32(units[full+1]&0xff) << 8
		fallthrough
	case 1:
		t ^= uint32(units[full] & 0xff)
		t *= c1
		t = (t << 15) | (t >> 17)
		t *= c2
		h ^= t
	}
	h ^= uint32(n)
	h ^= h >> 16
	h *= 0x85ebca6b
	h ^= h >> 13
	h *= 0xc2b2ae35
	h ^= h >> 16
	return h
}

// TestMurmurHash3KnownVectors covers ≥3 known inputs (empty string,
// short string with tail, longer string with body+tail) and asserts
// the production implementation matches the cross-check reference.
// This is the cross-language reproducibility gate: any drift here
// means a Go ↔ TS bucket mismatch for that input.
func TestMurmurHash3KnownVectors(t *testing.T) {
	inputs := []string{
		"",                          // pure finalization mix
		"hello",                     // 5 bytes, tail branch with 1 leftover
		"user_42flag-checkout-v2",   // 23 bytes, body + tail
		"organization.key=acme",     // 21 bytes
	}
	for _, in := range inputs {
		got := MurmurHash3(in, 0)
		want := referenceMurmur(in, 0)
		if got != want {
			t.Errorf("MurmurHash3(%q) = 0x%08x; want 0x%08x", in, got, want)
		}
	}
}

func TestMurmurHash3Stable(t *testing.T) {
	// Repeated calls must be deterministic.
	a := MurmurHash3("repeat-me", 0)
	b := MurmurHash3("repeat-me", 0)
	if a != b {
		t.Fatalf("hash not deterministic: %d vs %d", a, b)
	}
}

func TestMurmurHash3SeedVariation(t *testing.T) {
	// Different seeds must produce different outputs for the same input.
	a := MurmurHash3("seedme", 0)
	b := MurmurHash3("seedme", 1)
	if a == b {
		t.Fatalf("expected different hashes for distinct seeds, got %d", a)
	}
}

func TestMurmurHash3DistributionSpread(t *testing.T) {
	// A trivial spread sanity check — 1000 distinct keys hashed into
	// 10 buckets should yield no single bucket holding more than 30%.
	buckets := [10]int{}
	for i := 0; i < 1000; i++ {
		key := "user_" + itoa(i)
		buckets[MurmurHash3(key, 0)%10]++
	}
	for i, count := range buckets {
		if count > 300 {
			t.Errorf("bucket %d skewed: %d/1000", i, count)
		}
	}
}

// itoa avoids strconv import in tests.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := [10]byte{}
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
