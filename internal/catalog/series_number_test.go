package catalog

import "testing"

func TestParseSeriesNumber(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		value string
		want  float64
		ok    bool
	}{
		{name: "plain", value: "3", want: 3, ok: true},
		{name: "decimal", value: "2.5", want: 2.5, ok: true},
		{name: "number sign", value: "№4", want: 4, ok: true},
		{name: "hash prefix", value: "#12", want: 12, ok: true},
		{name: "word prefix", value: "Том 12", want: 12, ok: true},
		{name: "range takes first", value: "10-12", want: 10, ok: true},
		{name: "suffix dropped", value: "3a", want: 3, ok: true},
		{name: "spaces trimmed", value: "  7 ", want: 7, ok: true},
		{name: "empty", value: "", ok: false},
		{name: "non numeric", value: "Special", ok: false},
		{name: "dots only", value: "..", ok: false},
		{name: "double dot number", value: "2.5.6", ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ParseSeriesNumber(tc.value)
			if ok != tc.ok {
				t.Fatalf("ParseSeriesNumber(%q) ok = %v, want %v", tc.value, ok, tc.ok)
			}
			if ok && got != tc.want {
				t.Errorf("ParseSeriesNumber(%q) = %v, want %v", tc.value, got, tc.want)
			}
		})
	}
}
