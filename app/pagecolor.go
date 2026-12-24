package main

// Which ink reads on a line's colour: contrastInk of web/src/shared/colors.ts.

import (
	"math"
	"regexp"
	"strconv"
)

var reHexColor = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// hexRGB reads #abc or #aabbcc, already checked with reHexColor.
func hexRGB(hex string) (r, g, b uint8) {
	h := hex[1:]
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	n, _ := strconv.ParseUint(h, 16, 32)
	return uint8(n >> 16), uint8(n >> 8), uint8(n)
}

func luminanceOf(hex string) float64 {
	r, g, b := hexRGB(hex)
	lin := func(v uint8) float64 {
		c := float64(v) / 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func contrastOf(a, b string) float64 {
	la, lb := luminanceOf(a), luminanceOf(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}
