package titlenorm

import "testing"

func FuzzNormalize_idempotent(f *testing.F) {
	for _, s := range []string{"Breaking Bad", "the.office.us", "Movie-Name_2024", "", "A:B:C", "   spaces   ", "日本語タイトル", "UPPER.case-MiXeD"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		once := Normalize(s)
		if twice := Normalize(once); once != twice {
			t.Fatalf("Normalize(%q) = %q, then %q", s, once, twice)
		}
	})
}
