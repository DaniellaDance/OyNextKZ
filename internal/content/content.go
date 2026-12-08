// Package content performs automatic markup of media items: language detection
// for Kazakh (Cyrillic and Latin script), Russian and English, topic
// classification, tags, a summary and a confidence score that drives the
// editorial review queue.
//
// Kazakh is an agglutinative language, so matching is prefix/stem based:
// "футбол" matches "футболдан", "футболшылар". Latin-script Kazakh (2021
// alphabet, e.g. "Álemdegi eń úzdik") is normalised to Cyrillic before matching
// so one dictionary serves both scripts.
package content

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// Analysis is the markup result for one content item.
type Analysis struct {
	Lang           string   `json:"lang"`
	LangConfidence float64  `json:"lang_confidence"`
	Topics         []string `json:"topics"`
	Tags           []string `json:"tags"`
	Summary        string   `json:"summary"`
	Confidence     float64  `json:"confidence"`
	NeedsReview    bool     `json:"needs_review"`
}

// ReviewThreshold is the confidence below which an item goes to editorial review.
const ReviewThreshold = 0.60

// kazakhRunes are letters that exist in Kazakh Cyrillic but not in Russian.
var kazakhRunes = map[rune]bool{
	'ә': true, 'ғ': true, 'қ': true, 'ң': true, 'ө': true,
	'ұ': true, 'ү': true, 'һ': true, 'і': true,
}

// russianOnlyRunes never appear in native Kazakh words (useful as a signal that
// a Cyrillic text is Russian rather than Kazakh).
var russianOnlyRunes = map[rune]bool{
	'ы': true, 'э': true, 'ё': true, 'щ': true, 'ъ': true, 'ь': true,
}

// latinDetect are Kazakh-Latin letters that do not occur in English words.
var latinDetect = map[rune]bool{
	'á': true, 'ǵ': true, 'ń': true, 'ó': true, 'ú': true, 'ü': true, 'ı': true, 'ə': true,
}

// latinToCyr maps the 2021 Kazakh Latin alphabet onto Cyrillic. Every ASCII
// letter is covered so a Kazakh-Latin word is converted in full, not just its
// diacritics.
var latinToCyr = map[rune]rune{
	'a': 'а', 'á': 'ә', 'b': 'б', 'd': 'д', 'e': 'е', 'f': 'ф', 'g': 'г', 'ǵ': 'ғ',
	'h': 'һ', 'i': 'і', 'ı': 'ы', 'j': 'ж', 'k': 'к', 'l': 'л', 'm': 'м', 'n': 'н',
	'ń': 'ң', 'o': 'о', 'ó': 'ө', 'p': 'п', 'q': 'қ', 'r': 'р', 's': 'с', 't': 'т',
	'u': 'у', 'ú': 'ұ', 'v': 'в', 'w': 'у', 'x': 'х', 'y': 'й', 'z': 'з', 'c': 'ц',
	'ş': 'ш', 'ə': 'ә', 'ü': 'ү',
}

// topicKeywords maps a topic to keyword stems per language.
var topicKeywords = map[string]map[string][]string{
	"politics": {
		"ru": {"выбор", "парламент", "министр", "президент", "правительств", "аким", "политик", "депутат"},
		"kk": {"сайлау", "парламент", "министр", "президент", "үкімет", "әкім", "саясат", "депутат", "мәслихат"},
		"en": {"election", "parliament", "minister", "president", "government", "policy", "politics", "deputy"},
	},
	"economy": {
		"ru": {"экономик", "тенге", "инфляц", "бизнес", "рынок", "банк", "нефт", "бюджет", "экспорт"},
		"kk": {"экономика", "теңге", "инфляц", "бизнес", "нарық", "банк", "мұнай", "бюджет", "экспорт"},
		"en": {"economy", "inflation", "business", "market", "bank", "oil", "budget", "export", "tenge"},
	},
	"sport": {
		"ru": {"матч", "футбол", "бокс", "олимпиад", "чемпионат", "команд", "тренер", "гол", "турнир"},
		"kk": {"матч", "футбол", "бокс", "олимпиада", "чемпионат", "команда", "жаттықтырушы", "гол", "турнир", "құрама"},
		"en": {"match", "football", "boxing", "olympic", "championship", "team", "coach", "goal", "tournament"},
	},
	"culture": {
		"ru": {"культур", "фильм", "музык", "театр", "концерт", "фестивал", "книг", "выставк", "премьер"},
		"kk": {"мәдениет", "фильм", "музыка", "театр", "концерт", "фестиваль", "кітап", "көрме", "премьера", "домбыра"},
		"en": {"culture", "film", "music", "theatre", "concert", "festival", "book", "exhibition", "premiere"},
	},
	"technology": {
		"ru": {"технолог", "цифров", "интернет", "стартап", "искусственн", "робот", "смартфон", "нейросет", "данн"},
		"kk": {"технология", "цифрлық", "интернет", "стартап", "жасанды", "робот", "смартфон", "нейрожелі", "деректер"},
		"en": {"technology", "digital", "internet", "startup", "artificial", "robot", "smartphone", "data", "neural"},
	},
	"health": {
		"ru": {"здоров", "медицин", "врач", "вакцин", "больниц", "вирус", "пациент", "клиник"},
		"kk": {"денсаулық", "медицина", "дәрігер", "вакцина", "аурухана", "вирус", "пациент", "емхана"},
		"en": {"health", "medical", "doctor", "vaccine", "hospital", "virus", "patient", "clinic"},
	},
	"education": {
		"ru": {"образован", "школ", "студент", "университет", "учител", "экзамен", "курс", "грант"},
		"kk": {"білім", "мектеп", "студент", "университет", "мұғалім", "емтихан", "курс", "грант", "оқушы"},
		"en": {"education", "school", "student", "university", "teacher", "exam", "course", "grant"},
	},
	"society": {
		"ru": {"обществ", "семь", "жител", "город", "социолог", "волонтер", "мигрант", "жалп"},
		"kk": {"қоғам", "отбасы", "тұрғын", "қала", "әлеумет", "волонтер", "көшіп", "жастар"},
		"en": {"society", "family", "resident", "city", "social", "volunteer", "migrant", "youth"},
	},
	"environment": {
		"ru": {"эколог", "климат", "природ", "загрязнен", "заповедник", "выброс", "жасыл"},
		"kk": {"экология", "климат", "табиғат", "ластану", "қорық", "қалдық", "жасыл"},
		"en": {"climate", "environment", "nature", "pollution", "reserve", "emission", "green"},
	},
}

// langScript describes the writing systems supported per language.
var langScript = map[string]string{"kk": "cyrillic+latin", "ru": "cyrillic", "en": "latin"}

// Analyze produces the markup for one item. declaredLang may be empty.
func Analyze(title, body, declaredLang string) Analysis {
	text := strings.TrimSpace(title + "\n" + body)
	text, kkLatin := ToCyrillicKazakh(text)
	lang, langConf := DetectLang(text)
	if kkLatin && lang != "kk" {
		lang = "kk"
		langConf = math.Max(langConf, 0.75)
	}
	if declared := strings.ToLower(strings.TrimSpace(declaredLang)); declared != "" {
		if declared == lang {
			langConf = math.Max(langConf, 0.9)
		} else {
			// Trust the CMS declaration but remember the mismatch in confidence.
			lang = declared
			langConf = math.Min(langConf, 0.45)
		}
	}

	tokens := Tokens(text)
	scores := map[string]int{}
	tags := []string{}
	for topic, byLang := range topicKeywords {
		hits := 0
		for _, kw := range byLang[lang] {
			if Matches(tokens, kw) {
				hits++
				if len(tags) < 8 {
					tags = append(tags, kw)
				}
			}
		}
		if hits > 0 {
			scores[topic] = hits
		}
	}
	topics := topTopics(scores, 3)
	totalHits := 0
	for _, v := range scores {
		totalHits += v
	}
	conf := 0.5*langConf + 0.5*math.Min(1, float64(totalHits)/4)
	if len(topics) == 0 {
		conf = math.Min(conf, 0.4)
	}
	return Analysis{
		Lang:           lang,
		LangConfidence: round2(langConf),
		Topics:         topics,
		Tags:           dedupe(tags),
		Summary:        Summarize(body, 240),
		Confidence:     round2(conf),
		NeedsReview:    conf < ReviewThreshold,
	}
}

// DetectLang detects kk/ru/en from the script, Kazakh-specific letters and the
// presence of Russian-only letters.
func DetectLang(text string) (string, float64) {
	var cyr, lat, kk, ruOnly, total int
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Cyrillic, r):
			cyr++
			total++
			if kazakhRunes[unicode.ToLower(r)] {
				kk++
			}
			if russianOnlyRunes[unicode.ToLower(r)] {
				ruOnly++
			}
		case unicode.Is(unicode.Latin, r):
			lat++
			total++
		}
	}
	if total < 10 {
		return "ru", 0.2
	}
	cyrShare := float64(cyr) / float64(total)
	latShare := float64(lat) / float64(total)
	switch {
	case cyrShare >= 0.5:
		kkShare := float64(kk) / float64(max(cyr, 1))
		if kk >= 2 && kkShare >= 0.02 {
			return "kk", math.Min(1, 0.6+float64(kk)*0.02+kkShare)
		}
		if ruOnly > 0 {
			return "ru", math.Min(1, 0.75+cyrShare*0.25)
		}
		return "ru", math.Min(1, 0.6+cyrShare*0.4)
	case latShare >= 0.5:
		return "en", math.Min(1, 0.6+latShare*0.4)
	default:
		if cyrShare >= latShare {
			return "ru", 0.4
		}
		return "en", 0.4
	}
}

// ToCyrillicKazakh converts a Kazakh Latin text to Cyrillic when it clearly uses
// the Latin alphabet (two or more Kazakh-specific letters).
func ToCyrillicKazakh(text string) (string, bool) {
	distinct := 0
	for _, r := range strings.ToLower(text) {
		if latinDetect[r] {
			distinct++
		}
	}
	if distinct < 2 {
		return text, false
	}
	lower := strings.ToLower(text)
	converted := strings.NewReplacer("sh", "ш", "ch", "ч", "zh", "ж", "ı", "ы").Replace(lower)
	var b strings.Builder
	b.Grow(len(converted))
	for _, r := range converted {
		if sub, ok := latinToCyr[r]; ok {
			b.WriteRune(sub)
			continue
		}
		b.WriteRune(r)
	}
	return b.String(), true
}

// Tokens lowercases and splits text into word tokens.
func Tokens(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// Matches reports whether any token equals the stem or, for stems of four or
// more runes, starts with it. Prefix matching is what makes Kazakh agglutinated
// forms ("футболдан", "футболшылар") match the stem "футбол".
func Matches(tokens []string, stem string) bool {
	if stem == "" {
		return false
	}
	long := len([]rune(stem)) >= 4
	for _, tok := range tokens {
		if tok == stem {
			return true
		}
		if long && strings.HasPrefix(tok, stem) {
			return true
		}
	}
	return false
}

// Summarize returns the first n runes of body, collapsed to one paragraph.
func Summarize(body string, n int) string {
	clean := strings.Join(strings.Fields(body), " ")
	r := []rune(clean)
	if len(r) <= n {
		return clean
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

// Scripts exposes the writing systems supported for a language.
func Scripts(lang string) string { return langScript[lang] }

func topTopics(scores map[string]int, limit int) []string {
	type pair struct {
		topic string
		hits  int
	}
	list := make([]pair, 0, len(scores))
	for t, h := range scores {
		list = append(list, pair{t, h})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].hits != list[j].hits {
			return list[i].hits > list[j].hits
		}
		return list[i].topic < list[j].topic
	})
	out := make([]string, 0, limit)
	for i := 0; i < len(list) && i < limit; i++ {
		out = append(out, list[i].topic)
	}
	return out
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
