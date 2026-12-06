package secret

import (
	"encoding/binary"
	"unicode/utf16"
)

// EncodeBlob stores a password as UTF-16LE, the encoding Windows tools such
// as cmdkey and the Credential Manager window use for generic credentials.
func EncodeBlob(p string) []byte {
	u := utf16.Encode([]rune(p))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	return b
}

// DecodeBlob reads a stored password: UTF-16LE (cmdkey, EncodeBlob) when
// the blob has an even length and a zero high byte somewhere, else UTF-8.
func DecodeBlob(b []byte) string {
	if len(b) == 0 || len(b)%2 != 0 {
		return string(b)
	}
	zero := false
	for i := 1; i < len(b); i += 2 {
		if b[i] == 0 {
			zero = true
			break
		}
	}
	if !zero {
		return string(b)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	for len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1] // a trailing NUL some tools add
	}
	return string(utf16.Decode(u))
}
