package rtcore

import "testing"

func TestNormalizeNFC(t *testing.T) {
	decomposed := "e\u0301"
	if got := NormalizeNFC(decomposed); got != "é" {
		t.Fatalf("NormalizeNFC(%q) = %q, want %q", decomposed, got, "é")
	}
	already := "é 你好 😀"
	if got := NormalizeNFC(already); got != already {
		t.Fatalf("NormalizeNFC(NFC) changed string: %q", got)
	}
}

func TestValidUTF8String(t *testing.T) {
	valid := []string{"", "ascii", "你好", "😀", "\uFFFD"}
	for _, s := range valid {
		if !ValidUTF8String(s) {
			t.Errorf("ValidUTF8String(%q) = false, want true", s)
		}
	}
	invalid := []string{"\xff", "a\xc3", string([]byte{0xed, 0xa0, 0x80}), string([]byte{0xf4, 0x90, 0x80, 0x80})}
	for _, s := range invalid {
		if ValidUTF8String(s) {
			t.Errorf("ValidUTF8String(%q) = true, want false", s)
		}
	}
}

func TestScalarLen(t *testing.T) {
	cases := []struct {
		s    string
		want int
	}{
		{"", 0},
		{"abc", 3},
		{"你好", 2},
		{"😀", 1},
		{"e\u0301", 2},
		{"é", 1},
	}
	for _, tc := range cases {
		if got := ScalarLen(tc.s); got != tc.want {
			t.Errorf("ScalarLen(%q) = %d, want %d", tc.s, got, tc.want)
		}
	}
}

func TestTruncateScalars(t *testing.T) {
	cases := []struct {
		s         string
		max       int
		wantOut   string
		wantTrunc bool
	}{
		{"", 0, "", false},
		{"", 5, "", false},
		{"abc", 0, "", true},
		{"abc", 2, "ab", true},
		{"abc", 3, "abc", false},
		{"abc", 10, "abc", false},
		{"你好😀", 1, "你", true},
		{"你好😀", 2, "你好", true},
		{"你好😀", 3, "你好😀", false},
		{"e\u0301x", 1, "e", true},
		{"abc", -1, "", true},
	}
	for _, tc := range cases {
		got, truncated := TruncateScalars(tc.s, tc.max)
		if got != tc.wantOut || truncated != tc.wantTrunc {
			t.Errorf("TruncateScalars(%q, %d) = (%q, %v), want (%q, %v)", tc.s, tc.max, got, truncated, tc.wantOut, tc.wantTrunc)
		}
	}
}
