// Package helper — общие преобразования для сервисов и хендлеров.
package helper

import (
	"strings"
	"unicode"
)

// NormalizeName — название остановки без регистра, пунктуации и пробелов, «ё» как «е»:
// для сравнения названий одной остановки, размеченной по-разному.
func NormalizeName(s string) []rune {
	var out []rune
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if r == 'ё' {
				r = 'е'
			}
			out = append(out, r)
		}
	}

	return out
}
