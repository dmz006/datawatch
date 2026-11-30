package statuslog

// Edge coverage for two damage judgments that the existing fault tests do not
// pin down: a whole encrypted block that ends one record and begins the next,
// and a damaged tail whose inner block ends exactly at the file end. Each test
// passes on the current code and fails if its check is removed, when the
// crafted file would instead be repaired as if the tail were torn.

import (
	"encoding/binary"
	"encoding/json"
	"testing"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// TestRecordNotEndingWithItsBlockIsDamage pins the readSealed check that a log
// whose last whole block completes one record and still begins another is
// damage: the record that began in it never ends with a block, so opening must
// refuse the file rather than repair it by dropping the rest.
func TestRecordNotEndingWithItsBlockIsDamage(t *testing.T) {
	path := logPath(t)
	now := time.Now().UTC()

	e1 := entryOf(t, 1, now, "a", "one")
	e2 := entryOf(t, 2, now, "a", "two")
	e3 := entryOf(t, 3, now, "a", "three")

	// First block holds one whole record. Second block completes record two and
	// already holds sixteen bytes of record three, which no block completes; a
	// record that began in a block but does not end with one is damage.
	first := frame(lineOf(t, e1))
	second := append(frame(lineOf(t, e2)), frame(lineOf(t, e3))[:16]...)

	writeRaw(t, path, sealed(t, first, second))
	refused(t, path, testKey, ErrDamaged)
}

// TestBlockEndingExactlyAtFileEndIsDamage pins the isTornBlock check that a
// tail is damage when it contains a block ending exactly where the file ends:
// a torn write is short of its own declared length, so only a length field
// damaged or crafted in place leaves bytes after it that run whole to the end.
func TestBlockEndingExactlyAtFileEndIsDamage(t *testing.T) {
	path := logPath(t)
	e1 := entryOf(t, 1, time.Now().UTC(), "a", "one")

	// Damaged tail: a head length that is well formed but points past the file
	// end, then a whole block - well-formed declared length, and it ends
	// exactly at the file's last byte.
	innerLen := 100
	tail := make([]byte, 4+4+innerLen)
	binary.LittleEndian.PutUint32(tail[:4], 200)
	binary.LittleEndian.PutUint32(tail[4:8], uint32(innerLen))
	for i := 8; i < len(tail); i++ {
		tail[i] = 0xab
	}

	writeRaw(t, path, append(sealed(t, frame(lineOf(t, e1))), tail...))
	refused(t, path, testKey, ErrDamaged)
}

// entryOf makes one stored status entry with its sequence and time already set.
func entryOf(t *testing.T, seq uint64, at time.Time, id, value string) Entry {
	t.Helper()
	e := status(id, value)
	e.Seq, e.Time = seq, at
	return e
}

// lineOf returns the entry's stored line exactly as encode would marshal it,
// without the framing.
func lineOf(t *testing.T, e Entry) []byte {
	t.Helper()
	line, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return line
}

// sealed assembles a sealed log: the magic header, then one encrypted block per
// plaintext, each block framed as [u32le length][nonce][ciphertext], the same
// shape secfile.EncryptedLogWriter produces.
func sealed(t *testing.T, blocks ...[]byte) []byte {
	t.Helper()
	aead, err := chacha20poly1305.NewX(testKey)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]byte, len(sealedMagic))
	copy(out, sealedMagic)
	for _, block := range blocks {
		nonce := make([]byte, aead.NonceSize())
		ct := aead.Seal(nonce, nonce, block, nil)
		head := make([]byte, 4)
		binary.LittleEndian.PutUint32(head, uint32(len(ct)))
		out = append(out, head...)
		out = append(out, ct...)
	}
	return out
}
