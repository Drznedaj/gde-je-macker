package alerts

// titles[lang][kind+species]: short, no personal data, no place names.
var titles = map[string]map[string]string{
	"sr-Latn": {
		"lost/dog": "Nestao pas u blizini", "lost/cat": "Nestala mačka u blizini",
		"found/dog": "Pronađen pas u blizini", "found/cat": "Pronađena mačka u blizini",
	},
	"sr-Cyrl": {
		"lost/dog": "Нестао пас у близини", "lost/cat": "Нестала мачка у близини",
		"found/dog": "Пронађен пас у близини", "found/cat": "Пронађена мачка у близини",
	},
	"en": {
		"lost/dog": "Lost dog nearby", "lost/cat": "Lost cat nearby",
		"found/dog": "Found dog nearby", "found/cat": "Found cat nearby",
	},
}

// Title returns the alert title in lang (sr-Latn when lang is unknown).
func Title(lang, kind, species string) string {
	m, ok := titles[lang]
	if !ok {
		m = titles["sr-Latn"]
	}
	if t, ok := m[kind+"/"+species]; ok {
		return t
	}
	return fallbackTitle(lang)
}

func fallbackTitle(lang string) string {
	switch lang {
	case "sr-Cyrl":
		return "Кућни љубимац у близини"
	case "en":
		return "Pet nearby"
	}
	return "Ljubimac u blizini"
}
