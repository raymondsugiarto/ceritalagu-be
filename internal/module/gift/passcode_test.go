package gift

import "testing"

func TestNormalizePassCode_UppercasesAndTrims(t *testing.T) {
	if got := NormalizePassCode(" ab2c3 "); got != "AB2C3" {
		t.Fatalf("NormalizePassCode = %q, want %q", got, "AB2C3")
	}
}

func TestValidPassCode(t *testing.T) {
	cases := map[string]bool{
		"AB2C3":  true,
		"AB0C3":  false, // zero excluded
		"ABIC3":  false, // I excluded
		"ABCD":   false, // too short
		"ABCDEF": false, // too long
		"ab2c3":  false, // must be normalized first
	}
	for in, want := range cases {
		if got := ValidPassCode(in); got != want {
			t.Errorf("ValidPassCode(%q) = %v, want %v", in, got, want)
		}
	}
}
