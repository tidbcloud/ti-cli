package query

import (
	"encoding/json"
	"testing"
)

func TestApplyUsesJSONFieldNames(t *testing.T) {
	value := struct {
		Clusters []struct {
			ID string `json:"id"`
		} `json:"clusters"`
	}{
		Clusters: []struct {
			ID string `json:"id"`
		}{
			{ID: "cluster-1"},
		},
	}

	result, err := Apply("clusters[0].id", value)
	if err != nil {
		t.Fatalf("apply query: %v", err)
	}
	if result != "cluster-1" {
		t.Fatalf("expected cluster-1, got %#v", result)
	}
}

func TestApplyInvalidExpression(t *testing.T) {
	if _, err := Apply("clusters[", map[string]any{"clusters": []any{}}); err == nil {
		t.Fatal("expected invalid query to fail")
	}
}

func TestApplyPreservesLargeIntegersInProjections(t *testing.T) {
	items := []map[string]uint64{{"id": 9007199254740993}, {"id": 18446744073709551615}}
	got, err := Apply("[].id", items)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "[9007199254740993,18446744073709551615]" {
		t.Fatalf("projected IDs = %s", data)
	}
}

func TestApplyGroupedAndQuotedProjections(t *testing.T) {
	value := map[string]uint64{"id": 9007199254740993}
	for _, expression := range []string{
		"((id))",
		`{"target?": (id)}."target?"`,
		`{"escaped\">=max(": id}.* | [0]`,
		`['it\'s (ok)?', id] | [1]`,
		"[`\": != ? (\"`, id] | [1]",
	} {
		got, err := Apply(expression, value)
		if err != nil {
			t.Errorf("%s: %v", expression, err)
			continue
		}
		data, err := json.Marshal(got)
		if err != nil || string(data) != "9007199254740993" {
			t.Errorf("%s: got %s, err = %v", expression, data, err)
		}
	}
}

func TestApplyNumericFunctions(t *testing.T) {
	got, err := Apply("sum(@)", []any{1, 2.5, -1})
	if err != nil || got != 2.5 {
		t.Fatalf("sum = %v, err = %v", got, err)
	}
}

func TestApplyLargeIDFiltersAndFunctions(t *testing.T) {
	value := map[string]any{"events": []map[string]uint64{
		{"id": 9007199254740992}, {"id": 1},
	}}
	for _, tc := range []struct {
		expression string
		want       string
	}{
		{"events[?id > `0`].id", "[9007199254740992,1]"},
		{"events[?id == `9007199254740992`].id", "[9007199254740992]"},
		{"type(events[0].id)", `"number"`},
		{`type (("events"[0].id))`, `"number"`},
		{"max(events[].id)", "9007199254740992"},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			got, err := Apply(tc.expression, value)
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tc.want {
				t.Fatalf("got %s, want %s", data, tc.want)
			}
		})
	}
}
