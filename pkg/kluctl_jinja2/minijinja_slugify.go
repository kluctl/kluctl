package kluctl_jinja2

import (
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gosimple/unidecode"
	mj "github.com/mitsuhiko/minijinja/minijinja-go/v2"
	"github.com/mitsuhiko/minijinja/minijinja-go/v2/value"
	"golang.org/x/text/unicode/norm"
)

var (
	slugEntities = regexp.MustCompile(`&(?:[a-zA-Z][a-zA-Z0-9]*|#[0-9]+|#x[0-9a-fA-F]+);`)
	slugASCII    = regexp.MustCompile(`[^a-zA-Z0-9-]+`)
	slugUnicode  = regexp.MustCompile(`[^\pL\pN]+`)
	slugDashes   = regexp.MustCompile(`-+`)
)

func slugify(_ mj.FilterState, input value.Value, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
	if len(args) != 0 {
		return value.Undefined(), fmt.Errorf("slugify only accepts keyword options")
	}
	options, err := bindArgs(nil, kwargs, "entities", "decimal", "hexadecimal", "max_length", "word_boundary", "separator", "save_order", "stopwords", "regex_pattern", "lowercase", "replacements", "allow_unicode", "replacement_stage")
	if err != nil {
		return value.Undefined(), err
	}
	text, err := stringArg(input, "input")
	if err != nil {
		return value.Undefined(), err
	}
	optBool := func(i int, fallback bool) bool {
		if options[i].IsUndefined() {
			return fallback
		}
		return options[i].IsTrue()
	}
	entities, decimal, hexadecimal := optBool(0, true), optBool(1, true), optBool(2, true)
	wordBoundary, saveOrder := optBool(4, false), optBool(6, false)
	lowercase, allowUnicode := optBool(9, true), optBool(11, false)
	var maxLength int64
	if !options[3].IsUndefined() {
		var ok bool
		maxLength, ok = options[3].AsInt()
		if !ok {
			return value.Undefined(), fmt.Errorf("max_length must be an integer")
		}
	}
	separator := "-"
	if !options[5].IsUndefined() {
		separator, err = stringArg(options[5], "separator")
		if err != nil {
			return value.Undefined(), err
		}
	}
	stage := "both"
	if !options[12].IsUndefined() {
		stage = options[12].String()
		if stage != "pre" && stage != "post" && stage != "both" {
			return value.Undefined(), fmt.Errorf("replacement_stage must be pre, post or both")
		}
	}
	var replacements [][2]string
	for _, repl := range options[10].Iter() {
		v, ok := repl.AsSlice()
		if !ok || len(v) != 2 {
			return value.Undefined(), fmt.Errorf("replacements must contain pairs of strings")
		}
		old, err := stringArg(v[0], "replacement source")
		if err != nil {
			return value.Undefined(), err
		}
		new, err := stringArg(v[1], "replacement target")
		if err != nil {
			return value.Undefined(), err
		}
		replacements = append(replacements, [2]string{old, new})
	}
	replace := func(text string) string {
		for _, repl := range replacements {
			text = strings.ReplaceAll(text, repl[0], repl[1])
		}
		return text
	}
	if stage != "post" {
		text = replace(text)
	}
	text = strings.ReplaceAll(text, "'", "-")
	pattern, normalization := slugUnicode, norm.NFKC
	if !allowUnicode {
		pattern, normalization = slugASCII, norm.NFKD
		text = unidecode.Unidecode(normalization.String(text))
	}
	text = slugEntities.ReplaceAllStringFunc(text, func(entity string) string {
		if strings.HasPrefix(entity, "&#x") {
			if hexadecimal {
				return html.UnescapeString(entity)
			}
		} else if strings.HasPrefix(entity, "&#") {
			if decimal {
				return html.UnescapeString(entity)
			}
		} else if entities {
			return html.UnescapeString(entity)
		}
		return entity
	})
	text = normalization.String(text)
	if lowercase {
		text = strings.ToLower(text)
	}
	text = strings.ReplaceAll(text, "'", "")
	chars := []rune(text)
	var withoutNumberCommas strings.Builder
	for i, c := range chars {
		if c == ',' && i > 0 && i < len(chars)-1 && unicode.IsDigit(chars[i-1]) && unicode.IsDigit(chars[i+1]) {
			continue
		}
		withoutNumberCommas.WriteRune(c)
	}
	text = withoutNumberCommas.String()
	if options[8].IsTrue() {
		pattern, err = regexp.Compile(options[8].String())
		if err != nil {
			return value.Undefined(), err
		}
	}
	text = strings.Trim(slugDashes.ReplaceAllString(pattern.ReplaceAllString(text, "-"), "-"), "-")
	if words := options[7].Iter(); len(words) != 0 {
		excluded := make(map[string]bool, len(words))
		for _, w := range words {
			word := w.String()
			if lowercase {
				word = strings.ToLower(word)
			}
			excluded[word] = true
		}
		text = strings.Join(slices.DeleteFunc(strings.Split(text, "-"), func(w string) bool { return excluded[w] }), "-")
	}
	if stage != "pre" {
		text = replace(text)
	}
	if maxLength > 0 && maxLength < int64(utf8.RuneCountInString(text)) {
		text = truncateSlug(text, int(maxLength), wordBoundary, saveOrder)
	}
	return value.FromString(strings.ReplaceAll(text, "-", separator)), nil
}

func truncateSlug(text string, limit int, wordBoundary, saveOrder bool) string {
	if wordBoundary {
		var words []string
		length := 0
		for _, word := range strings.Split(text, "-") {
			n := utf8.RuneCountInString(word)
			if word != "" && length+n <= limit {
				words = append(words, word)
				length += n + 1
			} else if saveOrder {
				break
			}
		}
		if len(words) > 0 {
			return strings.Join(words, "-")
		}
	}
	return strings.Trim(string([]rune(text)[:limit]), "-")
}
