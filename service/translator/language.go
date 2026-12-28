package translator

import (
	"slices"
	"strings"
)

// Languages maps each source language to the languages it can be translated into
type Languages map[string][]string

// newLanguages pairs every source language with every target language except itself
func newLanguages(sources []string, targets []string) Languages {

	// Shrink every code to its base, and drop the duplicates that leaves ("en-GB" and "en-US")
	sources = baseLanguages(sources)
	targets = baseLanguages(targets)

	// Pair each source with all the *other* targets
	result := make(Languages, len(sources))

	for _, source := range sources {
		result[source] = slices.DeleteFunc(slices.Clone(targets), func(target string) bool {
			return target == source
		})
	}

	return result
}

// baseLanguages returns the sorted, unique base codes of a list of language tags
func baseLanguages(tags []string) []string {

	result := make([]string, 0, len(tags))

	for _, tag := range tags {
		if base := baseLanguage(tag); base != "" {
			result = append(result, base)
		}
	}

	slices.Sort(result)
	return slices.Compact(result)
}

// baseLanguage returns the lowercase base of a language tag, so "EN-US" and "pt_BR" become "en" and "pt"
func baseLanguage(tag string) string {

	tag = strings.ToLower(strings.TrimSpace(tag))

	if index := strings.IndexAny(tag, "-_"); index >= 0 {
		return tag[:index]
	}

	return tag
}
