// Package gift lets a buyer send a fully paid song to someone else through a link, opened with a
// 5-character pass code the buyer chose.
package gift

import "strings"

// PassCodeLength is the number of characters in a pass code.
const PassCodeLength = 5

// passCodeAlphabet leaves out 0, O, 1 and I so a code read aloud or copied by hand is not misread.
const passCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// NormalizePassCode trims surrounding spaces and uppercases the code. Recipients and buyers may type
// it in any case.
func NormalizePassCode(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

// ValidPassCode reports whether code is exactly PassCodeLength characters from passCodeAlphabet. It is
// strict: callers normalize first.
func ValidPassCode(code string) bool {
	if len(code) != PassCodeLength {
		return false
	}
	for i := 0; i < len(code); i++ {
		if strings.IndexByte(passCodeAlphabet, code[i]) < 0 {
			return false
		}
	}
	return true
}
