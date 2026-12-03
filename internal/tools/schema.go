package tools

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Schema is the subset of JSON Schema the engine understands. The same value is
// sent to the model as the tool's input_schema and enforced here in code, so
// the model's arguments are never trusted just because the model produced them.
type Schema struct {
	Type                 string             `json:"type,omitempty"`
	Description          string             `json:"description,omitempty"`
	Properties           map[string]*Schema `json:"properties,omitempty"`
	Required             []string           `json:"required,omitempty"`
	AdditionalProperties *bool              `json:"additionalProperties,omitempty"`
	Enum                 []string           `json:"enum,omitempty"`
	Pattern              string             `json:"pattern,omitempty"`
	MinLength            *int               `json:"minLength,omitempty"`
	MaxLength            *int               `json:"maxLength,omitempty"`
	Minimum              *float64           `json:"minimum,omitempty"`
	Maximum              *float64           `json:"maximum,omitempty"`
}

// Validate checks value against the schema and returns the first problem
// found, phrased so the model can correct itself.
func (s *Schema) Validate(value any) error { return s.validate("input", value) }

func (s *Schema) validate(path string, value any) error {
	switch s.Type {
	case "object":
		obj, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("%s must be an object", path)
		}
		for _, name := range s.Required {
			if _, ok := obj[name]; !ok {
				return fmt.Errorf("%s.%s is required", path, name)
			}
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			prop, known := s.Properties[k]
			if !known {
				if s.AdditionalProperties != nil && !*s.AdditionalProperties {
					return fmt.Errorf("%s.%s is not an accepted field", path, k)
				}
				continue
			}
			if err := prop.validate(path+"."+k, obj[k]); err != nil {
				return err
			}
		}
	case "string":
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("%s must be a string", path)
		}
		n := utf8.RuneCountInString(str)
		if s.MinLength != nil && n < *s.MinLength {
			return fmt.Errorf("%s must be at least %d characters", path, *s.MinLength)
		}
		if s.MaxLength != nil && n > *s.MaxLength {
			return fmt.Errorf("%s must be at most %d characters", path, *s.MaxLength)
		}
		if len(s.Enum) > 0 && !contains(s.Enum, str) {
			return fmt.Errorf("%s must be one of: %s", path, strings.Join(s.Enum, ", "))
		}
		if s.Pattern != "" {
			re, err := regexp.Compile(s.Pattern)
			if err != nil {
				return fmt.Errorf("%s has an invalid pattern in config", path)
			}
			if !re.MatchString(str) {
				return fmt.Errorf("%s has an invalid format (expected %s)", path, s.Pattern)
			}
		}
	case "number", "integer":
		num, ok := value.(float64)
		if !ok || math.IsNaN(num) || math.IsInf(num, 0) {
			return fmt.Errorf("%s must be a number", path)
		}
		if s.Type == "integer" && num != math.Trunc(num) {
			return fmt.Errorf("%s must be a whole number", path)
		}
		if s.Minimum != nil && num < *s.Minimum {
			return fmt.Errorf("%s must be at least %v", path, *s.Minimum)
		}
		if s.Maximum != nil && num > *s.Maximum {
			return fmt.Errorf("%s must be at most %v", path, *s.Maximum)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("%s must be true or false", path)
		}
	case "":
		return nil
	default:
		return fmt.Errorf("%s uses unsupported schema type %q", path, s.Type)
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}
