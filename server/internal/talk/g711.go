package talk

// G.711 encoders (ITU-T G.711), the codecs camera speakers take.

// ulaw encodes one 16-bit sample as mu-law (PCMU).
func ulaw(s int16) byte {
	const bias = 0x84
	const clip = 32635
	x := int(s)
	sign := 0
	if x < 0 {
		x = -x
		sign = 0x80
	}
	if x > clip {
		x = clip
	}
	x += bias
	exp := 7
	for mask := 0x4000; x&mask == 0 && exp > 0; mask >>= 1 {
		exp--
	}
	mant := (x >> (exp + 3)) & 0x0F
	return ^byte(sign | exp<<4 | mant)
}

// alaw encodes one 16-bit sample as A-law (PCMA).
func alaw(s int16) byte {
	x := int(s)
	sign := 0x80
	if x < 0 {
		x = -x - 1
		sign = 0
	}
	x >>= 3 // 13-bit magnitude
	var out int
	if x < 32 {
		out = x >> 1
	} else {
		exp := 1
		for v := x >> 5; v > 1 && exp < 7; v >>= 1 {
			exp++
		}
		out = exp<<4 | (x>>exp)&0x0F
	}
	return byte((out | sign) ^ 0x55)
}

// encoder returns the encoder for an RTP payload name.
func encoder(codec string) func(int16) byte {
	if codec == "PCMA" {
		return alaw
	}
	return ulaw
}
