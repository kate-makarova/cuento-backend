package Services

import (
	"cuento-backend/src/Entities"
	"sync"

	"github.com/frustra/bbcode"
	"github.com/nicksnyder/go-i18n/v2/i18n"
)

// ProfileForbiddenBBTags are the tags not allowed in character profile fields and signatures.
// The frontend hides the matching toolbar buttons (PROFILE_FORBIDDEN_BB_TAGS).
var ProfileForbiddenBBTags = []string{"video", "audio", "code", "spoiler", "npc", "hide", "*", "insert-post"}

var knownBBTags sync.Map

// isKnownBBTag reports whether the compiler has a handler for the tag. Unknown tags
// are echoed back as escaped plain text.
func isKnownBBTag(name string) bool {
	if known, ok := knownBBTags.Load(name); ok {
		return known.(bool)
	}
	raw := "[" + name + "]x[/" + name + "]"
	known := bbCompiler.Compile(raw) != bbcode.NewHTMLTag(raw).String()
	knownBBTags.Store(name, known)
	return known
}

// ValidateBBCode returns the first problem in text. A forbidden tag anywhere wins;
// otherwise it reports the first tag that is never closed (including one closed out
// of order) or closing tag with no opening tag. Unknown tags are ignored because
// they render as plain text.
func ValidateBBCode(text string, forbidden []string) *Entities.BBCodeError {
	isForbidden := make(map[string]bool, len(forbidden))
	for _, tag := range forbidden {
		isForbidden[tag] = true
	}

	var forbiddenErr, structureErr *Entities.BBCodeError
	var stack []string
	// Lex runs in a goroutine, so the channel is always drained.
	for tok := range bbcode.Lex(text) {
		if forbiddenErr != nil {
			continue
		}
		var name string
		switch tok.ID {
		case bbcode.OPENING_TAG:
			name = tok.Value.(bbcode.BBOpeningTag).Name
		case bbcode.CLOSING_TAG:
			name = tok.Value.(bbcode.BBClosingTag).Name
		default:
			continue
		}
		if !isKnownBBTag(name) {
			continue
		}
		if isForbidden[name] {
			forbiddenErr = &Entities.BBCodeError{Code: "forbidden", Tag: name}
			continue
		}
		if structureErr != nil {
			continue
		}
		if tok.ID == bbcode.OPENING_TAG {
			stack = append(stack, name)
			continue
		}
		if !containsTag(stack, name) {
			structureErr = &Entities.BBCodeError{Code: "unexpected_close", Tag: name}
			continue
		}
		if top := stack[len(stack)-1]; top != name {
			structureErr = &Entities.BBCodeError{Code: "unclosed", Tag: top}
			continue
		}
		stack = stack[:len(stack)-1]
	}
	if forbiddenErr != nil {
		return forbiddenErr
	}
	if structureErr == nil && len(stack) > 0 {
		structureErr = &Entities.BBCodeError{Code: "unclosed", Tag: stack[len(stack)-1]}
	}
	return structureErr
}

func containsTag(stack []string, name string) bool {
	for _, tag := range stack {
		if tag == name {
			return true
		}
	}
	return false
}

// LocalizeBBCodeError fills in the error's human-readable message.
func LocalizeBBCodeError(e *Entities.BBCodeError, localizer *i18n.Localizer) {
	e.Message = TData(localizer, "bbcode.error."+e.Code, map[string]interface{}{"Tag": e.Tag})
}
