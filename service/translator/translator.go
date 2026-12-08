package translator

// Translator turns HTML texts from one language into another
type Translator interface {

	// Name returns the vendor's name, as shown to people reading a translation
	Name() string

	// Translate translates texts into the target language. An empty source asks the vendor to detect it.
	Translate(texts []string, source string, target string) (Result, error)

	// Languages lists every language this vendor can translate, and what each one can become
	Languages() (Languages, error)
}

// Result holds translated texts in the order they were sent, plus the source language the vendor found
type Result struct {
	Texts            []string // the translations, in the same order as the texts sent
	DetectedLanguage string   // the lowercase base code of the source language, or "" if unknown
	Provider         string   // the name of the vendor that translated them
}
