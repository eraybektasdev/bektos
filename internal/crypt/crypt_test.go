package crypt

import (
	"bytes"
	"crypto/rand"
	"strings"
	"testing"
)

func roundtrip(t *testing.T, n int) {
	t.Helper()
	src := make([]byte, n)
	_, _ = rand.Read(src)
	var enc bytes.Buffer
	if err := Encrypt(&enc, bytes.NewReader(src), "gizli parola"); err != nil {
		t.Fatalf("n=%d encrypt: %v", n, err)
	}
	if int64(enc.Len()) != Overhead(int64(n)) {
		t.Fatalf("n=%d size %d != predicted %d", n, enc.Len(), Overhead(int64(n)))
	}
	if n > 100 && bytes.Contains(enc.Bytes(), src[:64]) {
		t.Fatal("plaintext visible in ciphertext")
	}
	var dec bytes.Buffer
	if err := Decrypt(&dec, bytes.NewReader(enc.Bytes()), "gizli parola"); err != nil {
		t.Fatalf("n=%d decrypt: %v", n, err)
	}
	if !bytes.Equal(dec.Bytes(), src) {
		t.Fatalf("n=%d roundtrip differs", n)
	}
}

func TestRoundtripSizes(t *testing.T) {
	for _, n := range []int{0, 1, 100, chunkSize - 1, chunkSize, chunkSize + 1, 2 * chunkSize, 3*chunkSize + 17} {
		roundtrip(t, n)
	}
}

func TestWrongPassphrase(t *testing.T) {
	var enc bytes.Buffer
	_ = Encrypt(&enc, strings.NewReader("sırlar"), "doğru")
	if err := Decrypt(&bytes.Buffer{}, bytes.NewReader(enc.Bytes()), "yanlış"); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
}

func TestTamperTruncateReorder(t *testing.T) {
	src := make([]byte, 3*chunkSize+5)
	_, _ = rand.Read(src)
	var enc bytes.Buffer
	_ = Encrypt(&enc, bytes.NewReader(src), "p")
	b := enc.Bytes()

	flip := append([]byte{}, b...)
	flip[len(flip)/2] ^= 1
	if err := Decrypt(&bytes.Buffer{}, bytes.NewReader(flip), "p"); err == nil {
		t.Error("bit flip not detected")
	}
	// cut exactly at a chunk boundary: must not look like a complete file
	cut := len(magic) + saltLen + 2*(4+chunkSize+tagLen)
	if err := Decrypt(&bytes.Buffer{}, bytes.NewReader(b[:cut]), "p"); err == nil {
		t.Error("truncation at a chunk boundary not detected")
	}
	if err := Decrypt(&bytes.Buffer{}, bytes.NewReader(b[:len(b)-3]), "p"); err == nil {
		t.Error("truncation mid-chunk not detected")
	}
	if err := Decrypt(&bytes.Buffer{}, bytes.NewReader(append(append([]byte{}, b...), 1, 2, 3)), "p"); err == nil {
		t.Error("trailing garbage not detected")
	}
	// swap the first two chunks
	hdr := len(magic) + saltLen
	c := 4 + chunkSize + tagLen
	sw := append([]byte{}, b[:hdr]...)
	sw = append(sw, b[hdr+c:hdr+2*c]...)
	sw = append(sw, b[hdr:hdr+c]...)
	sw = append(sw, b[hdr+2*c:]...)
	if err := Decrypt(&bytes.Buffer{}, bytes.NewReader(sw), "p"); err == nil {
		t.Error("chunk reordering not detected")
	}
	if err := Decrypt(&bytes.Buffer{}, strings.NewReader("not encrypted at all, just text........"), "p"); err == nil {
		t.Error("plain data accepted")
	}
	if err := Encrypt(&bytes.Buffer{}, strings.NewReader("x"), ""); err == nil {
		t.Error("empty passphrase accepted")
	}
}
