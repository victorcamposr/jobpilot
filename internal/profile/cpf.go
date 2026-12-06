package profile

import "strings"

// CPFDigits returns the digits of a CPF, dropping dots, dashes and spaces.
func CPFDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ValidCPF checks the format and both check digits of a CPF, written with or
// without punctuation (000.000.000-00).
func ValidCPF(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9') && r != '.' && r != '-' && r != ' ' {
			return false
		}
	}
	d := CPFDigits(s)
	if len(d) != 11 || strings.Count(d, d[:1]) == 11 {
		return false
	}
	check := func(n int) byte {
		sum := 0
		for i := 0; i < n; i++ {
			sum += int(d[i]-'0') * (n + 1 - i)
		}
		v := sum * 10 % 11
		if v == 10 {
			v = 0
		}
		return byte('0' + v)
	}
	return d[9] == check(9) && d[10] == check(10)
}

// FormatCPF writes a CPF as 000.000.000-00.
func FormatCPF(s string) string {
	d := CPFDigits(s)
	if len(d) != 11 {
		return s
	}
	return d[:3] + "." + d[3:6] + "." + d[6:9] + "-" + d[9:]
}
