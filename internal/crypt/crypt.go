// Package crypt encrypts backup archives before they leave the server: AES-256-GCM in 64 KiB
// chunks (streaming, constant memory), key derived from a passphrase with scrypt.
//
// Format: "BKTENC1\n" | salt(16) | chunks. A chunk is len(4, big endian) | AES-GCM(ciphertext+tag).
// The nonce is the chunk counter; the additional data marks the final chunk, so truncation,
// reordering and tampering are all detected.
package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/crypto/scrypt"
)

const (
	magic     = "BKTENC1\n"
	chunkSize = 64 << 10
	saltLen   = 16
	tagLen    = 16
)

// Overhead returns the encrypted size of a plaintext of n bytes.
func Overhead(n int64) int64 {
	chunks := (n + chunkSize - 1) / chunkSize
	if chunks == 0 {
		chunks = 1
	}
	return int64(len(magic)+saltLen) + n + chunks*(4+tagLen)
}

func aead(pass string, salt []byte) (cipher.AEAD, error) {
	key, err := scrypt.Key([]byte(pass), salt, 1<<15, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func nonce(counter uint64) []byte {
	n := make([]byte, 12)
	binary.BigEndian.PutUint64(n[4:], counter)
	return n
}

// Encrypt reads all of src and writes the encrypted stream to dst.
func Encrypt(dst io.Writer, src io.Reader, pass string) error {
	if pass == "" {
		return errors.New("parola boş")
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	g, err := aead(pass, salt)
	if err != nil {
		return err
	}
	if _, err := dst.Write(append([]byte(magic), salt...)); err != nil {
		return err
	}
	buf, next := make([]byte, chunkSize), make([]byte, chunkSize)
	n, err := io.ReadFull(src, buf)
	var counter uint64
	for {
		final := err == io.EOF || err == io.ErrUnexpectedEOF
		var nn int
		var nerr error
		if !final && err == nil {
			nn, nerr = io.ReadFull(src, next) // look ahead: is this the last chunk?
			final = nn == 0 && nerr == io.EOF
		} else if err != nil && !final {
			return err
		}
		ad := []byte{0}
		if final {
			ad[0] = 1
		}
		ct := g.Seal(nil, nonce(counter), buf[:n], ad)
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(ct)))
		if _, e := dst.Write(append(l[:], ct...)); e != nil {
			return e
		}
		if final {
			return nil
		}
		counter++
		buf, next = next, buf
		n, err = nn, nerr
		if err == io.EOF && n == 0 {
			return errors.New("iç hata")
		}
	}
}

// Decrypt reverses Encrypt; it fails on a wrong passphrase, tampering or truncation.
func Decrypt(dst io.Writer, src io.Reader, pass string) error {
	hdr := make([]byte, len(magic)+saltLen)
	if _, err := io.ReadFull(src, hdr); err != nil || string(hdr[:len(magic)]) != magic {
		return errors.New("şifreli yedek biçimi tanınmadı")
	}
	g, err := aead(pass, hdr[len(magic):])
	if err != nil {
		return err
	}
	var counter uint64
	for {
		var l [4]byte
		if _, err := io.ReadFull(src, l[:]); err != nil {
			return errors.New("şifreli yedek yarım (kesilmiş)")
		}
		n := binary.BigEndian.Uint32(l[:])
		if n < tagLen || n > chunkSize+tagLen {
			return errors.New("şifreli yedek bozuk")
		}
		ct := make([]byte, n)
		if _, err := io.ReadFull(src, ct); err != nil {
			return errors.New("şifreli yedek yarım (kesilmiş)")
		}
		// try as a middle chunk first, then as the final one
		pt, err := g.Open(nil, nonce(counter), ct, []byte{0})
		final := false
		if err != nil {
			if pt, err = g.Open(nil, nonce(counter), ct, []byte{1}); err != nil {
				return errors.New("parola yanlış ya da yedek bozulmuş")
			}
			final = true
		}
		if _, err := dst.Write(pt); err != nil {
			return err
		}
		if final {
			var one [1]byte
			if k, _ := src.Read(one[:]); k != 0 {
				return errors.New("şifreli yedekte fazladan veri var")
			}
			return nil
		}
		counter++
	}
}
