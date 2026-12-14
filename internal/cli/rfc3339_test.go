package cli

import "testing"

func TestParseRFC3339Flag(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		wantOK bool
	}{
		{name: "zulu", raw: "2026-01-01T00:00:00Z", wantOK: true},
		{name: "fractional", raw: "2026-01-01T00:00:00.123456789Z", wantOK: true},
		{name: "positive offset", raw: "2026-01-01T08:00:00+08:00", wantOK: true},
		{name: "negative offset", raw: "2026-01-01T00:00:00-08:00", wantOK: true},
		{name: "zero offset", raw: "2026-01-01T00:00:00-00:00", wantOK: true},
		{name: "one digit hour", raw: "2026-01-01T0:00:00Z", wantOK: true},
		{name: "comma fraction", raw: "2026-01-01T00:00:00,5Z", wantOK: true},
		{name: "max offset", raw: "2026-01-01T00:00:00+23:59", wantOK: true},
		{name: "offset hour 24", raw: "2026-01-01T00:00:00+24:00", wantOK: false},
		{name: "negative offset hour 24", raw: "2026-01-01T00:00:00-24:00", wantOK: false},
		{name: "offset minute 60", raw: "2026-01-01T00:00:00+00:60", wantOK: false},
		{name: "negative offset minute 60", raw: "2026-01-01T00:00:00-00:60", wantOK: false},
		{name: "malformed", raw: "yesterday", wantOK: false},
		{name: "date only", raw: "2026-01-01", wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := parseRFC3339Flag(tc.raw)
			if ok != tc.wantOK {
				t.Fatalf("parseRFC3339Flag(%q) ok = %v, want %v", tc.raw, ok, tc.wantOK)
			}
		})
	}
}
