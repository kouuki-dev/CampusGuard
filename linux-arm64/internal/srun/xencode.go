package srun

// sencode packs bytes into little-endian uint32 words. When key is true it
// appends the original byte length as the final word.
func sencode(msg []byte, key bool) []uint32 {
	l := len(msg)
	pwd := make([]uint32, 0, l/4+2)
	for i := 0; i < l; i += 4 {
		var w uint32
		for j := 0; j < 4; j++ {
			if i+j < l {
				w |= uint32(msg[i+j]) << (8 * uint(j))
			}
		}
		pwd = append(pwd, w)
	}
	if key {
		pwd = append(pwd, uint32(l))
	}
	return pwd
}

// lencode packs uint32 words into little-endian bytes. When key is true the
// result is truncated to the original length stored in the final word.
func lencode(pwd []uint32, key bool) []byte {
	l := len(pwd)
	ll := (l - 1) << 2
	if key {
		m := int(pwd[l-1])
		if m < ll-3 || m > ll {
			return nil
		}
		ll = m
	}
	out := make([]byte, 0, l*4)
	for _, w := range pwd {
		out = append(out, byte(w), byte(w>>8), byte(w>>16), byte(w>>24))
	}
	if key {
		return out[:ll]
	}
	return out
}

// XEncode implements the classic Srun xEncode(str, key) transformation.
func XEncode(msg, key string) []byte {
	if msg == "" {
		return nil
	}
	pwd := sencode([]byte(msg), true)
	pwdk := sencode([]byte(key), false)
	if len(pwdk) < 4 {
		pwdk = append(pwdk, make([]uint32, 4-len(pwdk))...)
	}
	n := len(pwd) - 1
	z := pwd[n]
	y := pwd[0]
	const c uint32 = 0x86014019 | 0x183639A0
	var d uint32
	var m uint32
	q := 6 + 52/(n+1)
	for q > 0 {
		d += c
		e := int((d >> 2) & 3)
		p := 0
		for p < n {
			y = pwd[p+1]
			m = (z >> 5) ^ (y << 2)
			m += ((y >> 3) ^ (z << 4)) ^ (d ^ y)
			m += pwdk[(p&3)^e] ^ z
			pwd[p] += m
			z = pwd[p]
			p++
		}
		y = pwd[0]
		m = (z >> 5) ^ (y << 2)
		m += ((y >> 3) ^ (z << 4)) ^ (d ^ y)
		m += pwdk[(n&3)^e] ^ z
		pwd[n] += m
		z = pwd[n]
		q--
	}
	return lencode(pwd, false)
}
