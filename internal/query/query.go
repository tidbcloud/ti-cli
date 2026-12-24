package query

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/jmespath/go-jmespath"
)

// Apply evaluates a JMESPath expression against a JSON-shaped copy of value.
func Apply(expression string, value any) (any, error) {
	if expression == "" {
		return value, nil
	}

	normalized, err := normalize(expression, value)
	if err != nil {
		return nil, err
	}

	result, err := jmespath.Search(expression, normalized)
	if err != nil {
		return nil, fmt.Errorf("evaluate JMESPath expression: %w", err)
	}
	return result, nil
}

func normalize(expression string, value any) (any, error) {
	if value == nil {
		return nil, nil
	}

	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("marshal query input: %w", err)
	}

	var normalized any
	decoder := json.NewDecoder(bytes.NewReader(data))
	// Projections can pass JSON numbers through unchanged. Filters, comparisons
	// and functions need go-jmespath's native float64 operands, even for IDs.
	if !needsNumericEvaluation(expression) {
		decoder.UseNumber()
	}
	if err := decoder.Decode(&normalized); err != nil {
		return nil, fmt.Errorf("unmarshal query input: %w", err)
	}
	return normalized, nil
}

// needsNumericEvaluation recognizes operators and function calls outside quoted
// identifiers, raw strings and JSON literals. JMESPath still validates the syntax.
func needsNumericEvaluation(expression string) bool {
	var quote byte
	var afterName bool
	for i := 0; i < len(expression); i++ {
		c := expression[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			} else if c == '\\' && i+1 < len(expression) && (quote != '\'' || expression[i+1] == '\'') {
				// In a raw string only an escaped single quote is special.
				i++
			}
			continue
		}

		switch c {
		case '"', '\'', '`':
			quote = c
		case ' ', '\t', '\r', '\n':
			continue
		case '?', '<', '>', '=':
			return true
		case '(':
			// A function name may be separated from '(' by whitespace.
			if afterName {
				return true
			}
		}
		afterName = c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
	}
	return false
}
