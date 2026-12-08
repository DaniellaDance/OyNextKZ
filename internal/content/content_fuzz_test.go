package content

import (
	"testing"
	"unicode/utf8"
)

func FuzzTokens(f *testing.F) {
	f.Add("футболдан құрама")
	f.Add("Hello, world! 123")
	f.Fuzz(func(t *testing.T, s string) {
		toks := Tokens(s)
		for _, tk := range toks {
			if !utf8.ValidString(tk) {
				t.Fatalf("invalid utf8 token %q", tk)
			}
		}
	})
}

func FuzzAnalyze(f *testing.F) {
	f.Add("Қазақстанда жаңа технологиялық парк ашылды", "Алматыда цифрлық стартаптар", "kk")
	f.Fuzz(func(t *testing.T, title, body, lang string) {
		a := Analyze(title, body, lang)
		if a.Lang != "" && a.Lang != "kk" && a.Lang != "ru" && a.Lang != "en" {
			t.Fatalf("unexpected lang %q", a.Lang)
		}
	})
}
