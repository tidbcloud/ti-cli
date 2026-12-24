package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/jmespath/go-jmespath"
)

// Apply evaluates a JMESPath expression against a JSON-shaped copy of value.
func Apply(expression string, value any) (any, error) {
	if expression == "" {
		return value, nil
	}

	normalized, err := normalize(value)
	if err != nil {
		return nil, err
	}

	result, err := jmespath.Search(expression, normalized)
	if err != nil {
		return nil, fmt.Errorf("evaluate JMESPath expression: %w", err)
	}
	return result, nil
}

func normalize(value any) (any, error) {
	if value == nil {
		return nil, nil
	}

	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("marshal query input: %w", err)
	}

	var normalized any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&normalized); err != nil {
		return nil, fmt.Errorf("unmarshal query input: %w", err)
	}
	return normalizeNumbers(normalized), nil
}

// go-jmespath expects float64 for numeric functions and comparisons. Preserve
// integers outside the safe range as JSON numbers so projections stay exact.
func normalizeNumbers(value any) any {
	switch v := value.(type) {
	case json.Number:
		n, err := v.Float64()
		if err != nil || (math.Abs(n) >= 1<<53 && !strings.ContainsAny(v.String(), ".eE")) {
			return v
		}
		return n
	case []any:
		for i, item := range v {
			v[i] = normalizeNumbers(item)
		}
	case map[string]any:
		for key, item := range v {
			v[key] = normalizeNumbers(item)
		}
	}
	return value
}
