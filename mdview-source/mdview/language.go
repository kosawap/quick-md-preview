package main

func validLanguage(language string) bool {
	return language == "system" || language == "ja" || language == "en"
}

func effectiveLanguage(language string) string {
	if language == "ja" || language == "en" {
		return language
	}
	return systemLanguage()
}

func textFor(language, japanese, english string) string {
	if effectiveLanguage(language) == "ja" {
		return japanese
	}
	return english
}

func appText(japanese, english string) string {
	return textFor(currentPreferences().Language, japanese, english)
}
