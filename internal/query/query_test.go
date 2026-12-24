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
	items := []struct {
		ID    uint64 `json:"id"`
		Count int    `json:"count"`
	}{
		{1, 1}, {9007199254740993, 2}, {18446744073709551615, 3},
	}
	got, err := Apply("[?count > `1`].id", items)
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

func TestApplyNumericFunctions(t *testing.T) {
	got, err := Apply("sum(@)", []any{1, 2.5, -1})
	if err != nil || got != 2.5 {
		t.Fatalf("sum = %v, err = %v", got, err)
	}
}
