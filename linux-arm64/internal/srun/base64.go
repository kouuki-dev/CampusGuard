// Package srun implements the pure-HTTP Srun3K portal protocol.
package srun

import "strings"

// srunAlphabet is the Srun custom Base64 alphabet (verified against portal
// samples / reference implementations).
const srunAlphabet = "LVoJPiCN2R8G90yg+hmFHuacZ1OWMnrsSTXkYpUq/3dlbfKwv6xztjI7DeBE45QA"

// Base64Encode encodes data with the Srun custom alphabet and '=' padding.
func Base64Encode(s []byte) string {
	if len(s) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(((len(s) + 2) / 3) * 4)
	imax := len(s) - len(s)%3
	for i := 0; i < imax; i += 3 {
		b10 := uint32(s[i])<<16 | uint32(s[i+1])<<8 | uint32(s[i+2])
		b.WriteByte(srunAlphabet[(b10>>18)&63])
		b.WriteByte(srunAlphabet[(b10>>12)&63])
		b.WriteByte(srunAlphabet[(b10>>6)&63])
		b.WriteByte(srunAlphabet[b10&63])
	}
	switch len(s) - imax {
	case 1:
		b10 := uint32(s[imax]) << 16
		b.WriteByte(srunAlphabet[(b10>>18)&63])
		b.WriteByte(srunAlphabet[(b10>>12)&63])
		b.WriteString("==")
	case 2:
		b10 := uint32(s[imax])<<16 | uint32(s[imax+1])<<8
		b.WriteByte(srunAlphabet[(b10>>18)&63])
		b.WriteByte(srunAlphabet[(b10>>12)&63])
		b.WriteByte(srunAlphabet[(b10>>6)&63])
		b.WriteByte('=')
	}
	return b.String()
}
