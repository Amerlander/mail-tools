package mailparse

import (
	"strings"
	"unicode/utf8"
)

// punycodeToUnicode wie punycode.toUnicode (punycode.js): jede Marke "xn--..." wird dekodiert; ok=false, wenn
// eine Marke ungueltig ist (punycode.js wirft dann, mailparser laesst die Adresse unveraendert).
func punycodeToUnicode(domain string) (string, bool) {
	// punycode.js trennt am @ und an den Punkt-Varianten
	r := strings.NewReplacer("。", ".", "．", ".", "｡", ".")
	parts := strings.Split(r.Replace(domain), ".")
	for i, p := range parts {
		if strings.HasPrefix(strings.ToLower(p), "xn--") {
			d, ok := punyDecode(strings.ToLower(p[4:]))
			if !ok {
				return "", false
			}
			parts[i] = d
		}
	}
	return strings.Join(parts, "."), true
}

const (
	pyBase        = 36
	pyTMin        = 1
	pyTMax        = 26
	pySkew        = 38
	pyDamp        = 700
	pyInitialBias = 72
	pyInitialN    = 128
)

func pyAdapt(delta, numPoints int, first bool) int {
	if first {
		delta /= pyDamp
	} else {
		delta /= 2
	}
	delta += delta / numPoints
	k := 0
	for delta > ((pyBase-pyTMin)*pyTMax)/2 {
		delta /= pyBase - pyTMin
		k += pyBase
	}
	return k + (pyBase-pyTMin+1)*delta/(delta+pySkew)
}

func pyDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c-'0') + 26
	case c >= 'A' && c <= 'Z':
		return int(c - 'A')
	case c >= 'a' && c <= 'z':
		return int(c - 'a')
	}
	return pyBase
}

func punyDecode(input string) (string, bool) {
	var output []rune
	basic := strings.LastIndexByte(input, '-')
	if basic < 0 {
		basic = 0
	}
	for j := 0; j < basic; j++ {
		if input[j] >= 0x80 {
			return "", false
		}
		output = append(output, rune(input[j]))
	}
	n, bias, i := pyInitialN, pyInitialBias, 0
	idx := 0
	if basic > 0 {
		idx = basic + 1
	}
	for idx < len(input) {
		oldi, w := i, 1
		for k := pyBase; ; k += pyBase {
			if idx >= len(input) {
				return "", false
			}
			digit := pyDigit(input[idx])
			idx++
			if digit >= pyBase || digit > (1<<31-1-i)/w {
				return "", false
			}
			i += digit * w
			t := k - bias
			if k <= bias {
				t = pyTMin
			} else if k >= bias+pyTMax {
				t = pyTMax
			}
			if digit < t {
				break
			}
			if w > (1<<31-1)/(pyBase-t) {
				return "", false
			}
			w *= pyBase - t
		}
		out := len(output) + 1
		bias = pyAdapt(i-oldi, out, oldi == 0)
		if i/out > 1<<31-1-n {
			return "", false
		}
		n += i / out
		i %= out
		if n > utf8.MaxRune {
			return "", false
		}
		output = append(output[:i], append([]rune{rune(n)}, output[i:]...)...)
		i++
	}
	return string(output), true
}
