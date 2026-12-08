package content

import (
	"testing"
)

func TestAnalyzeKazakh(t *testing.T) {
	a := Analyze("Ұлттық құрама футболдан жеңіске жетті", "Ұлттық құрама матчта жеңіске жетті. Жаттықтырушы команданы мақтады, турнир жалғасады.", "")
	if a.Lang != "kk" {
		t.Fatalf("lang = %s, want kk", a.Lang)
	}
	if !contains(a.Topics, "sport") {
		t.Fatalf("topics = %v, want sport", a.Topics)
	}
	if a.NeedsReview {
		t.Fatalf("confidence %.2f should not need review", a.Confidence)
	}
}

func TestAnalyzeKazakhLatin(t *testing.T) {
	a := Analyze("Álemdegi eń üzdik futboldan jańalyqtar", "Ulttyq qurama matchta jeńiske jetti, jattyqtyrushy komandany maqtady.", "")
	if a.Lang != "kk" {
		t.Fatalf("lang = %s, want kk", a.Lang)
	}
	if !contains(a.Topics, "sport") {
		t.Fatalf("topics = %v, want sport", a.Topics)
	}
}

func TestAnalyzeRussian(t *testing.T) {
	a := Analyze("Сборная выиграла чемпионат по боксу", "Матч закончился победой. Тренер и команда показали отличный футбол и турнир продолжается.", "")
	if a.Lang != "ru" {
		t.Fatalf("lang = %s, want ru", a.Lang)
	}
	if !contains(a.Topics, "sport") {
		t.Fatalf("topics = %v, want sport", a.Topics)
	}
}

func TestAnalyzeEnglish(t *testing.T) {
	a := Analyze("National team wins boxing championship", "The match ended with a win. The coach praised the team ahead of the tournament.", "")
	if a.Lang != "en" {
		t.Fatalf("lang = %s, want en", a.Lang)
	}
	if !contains(a.Topics, "sport") {
		t.Fatalf("topics = %v, want sport", a.Topics)
	}
}

func TestAnalyzeShortNeedsReview(t *testing.T) {
	a := Analyze("Жаңалықтар", "Қысқа хабарлама.", "")
	if !a.NeedsReview {
		t.Fatalf("short item should need review (conf %.2f)", a.Confidence)
	}
}

func TestToCyrillicKazakh(t *testing.T) {
	got, ok := ToCyrillicKazakh("Álemdegi eń üzdik")
	if !ok {
		t.Fatal("expected conversion")
	}
	if got != "әлемдегі ең үздік" {
		t.Fatalf("got %q", got)
	}
}

func TestMatchesAgglutination(t *testing.T) {
	tokens := Tokens("футболдан ұлттық құрама")
	if !Matches(tokens, "футбол") {
		t.Fatal("expected stem to match agglutinated form")
	}
	if !Matches(tokens, "құрама") {
		t.Fatal("expected exact match")
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
