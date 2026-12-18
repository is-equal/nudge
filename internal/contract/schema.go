package contract

import (
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// Schema infers the input schema of In and makes it strict: no null anywhere, and no unknown
// property (the inference already sets additionalProperties to false). Then each rule adds a
// limit, such as an enum or a maximum, to one property.
func Schema[In any](rules ...Rule) *jsonschema.Schema {
	s, err := jsonschema.For[In](nil)
	if err != nil {
		panic("contract: input schema: " + err.Error())
	}
	dropNull(s)
	for _, rule := range rules {
		rule(s)
	}
	return s
}

// Rule changes one part of a schema.
type Rule func(*jsonschema.Schema)

// At applies changes to the property at path. A path is dot-separated property names; "[]" steps
// into the items of an array, as in "changes.[].op".
func At(path string, changes ...func(*jsonschema.Schema)) Rule {
	return func(s *jsonschema.Schema) {
		node := s
		for _, step := range strings.Split(path, ".") {
			if step == "[]" {
				node = node.Items
			} else {
				node = node.Properties[step]
			}
			if node == nil {
				panic("contract: schema has no property " + path)
			}
		}
		for _, change := range changes {
			change(node)
		}
	}
}

// Enum limits a string to the given values.
func Enum(values ...string) func(*jsonschema.Schema) {
	return func(s *jsonschema.Schema) {
		s.Enum = nil
		for _, v := range values {
			s.Enum = append(s.Enum, v)
		}
	}
}

// Range limits a number.
func Range(min, max float64) func(*jsonschema.Schema) {
	return func(s *jsonschema.Schema) { s.Minimum, s.Maximum = &min, &max }
}

// Items limits the length of an array.
func Items(min, max int) func(*jsonschema.Schema) {
	return func(s *jsonschema.Schema) { s.MinItems, s.MaxItems = &min, &max }
}

// MinItems requires at least min items and sets no maximum, for a tool whose maximum is a
// configured limit: going over it is LIMIT_EXCEEDED from the handler, not a schema error.
func MinItems(min int) func(*jsonschema.Schema) {
	return func(s *jsonschema.Schema) { s.MinItems = &min }
}

// Length limits the length of a string.
func Length(min, max int) func(*jsonschema.Schema) {
	return func(s *jsonschema.Schema) { s.MinLength, s.MaxLength = &min, &max }
}

// Pattern limits a string to a regular expression.
func Pattern(re string) func(*jsonschema.Schema) {
	return func(s *jsonschema.Schema) { s.Pattern = re }
}

// dropNull removes "null" from every type list, because Go slices and maps infer as nullable and
// a tool never accepts null.
func dropNull(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if len(s.Types) > 0 {
		var kept []string
		for _, t := range s.Types {
			if t != "null" {
				kept = append(kept, t)
			}
		}
		s.Types = nil
		if len(kept) == 1 {
			s.Type = kept[0]
		} else {
			s.Types = kept
		}
	}
	dropNull(s.Items)
	for _, p := range s.Properties {
		dropNull(p)
	}
}
