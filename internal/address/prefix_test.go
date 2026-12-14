package address

import (
	"slices"
	"testing"
)

func TestParsePrefixes(t *testing.T) {
	tests := []struct {
		raw  string
		want []string
	}{
		{"", nil},
		{" ,; ", nil},
		{"storm", []string{"storm"}},
		{"storm,", []string{"storm"}},
		{"Storm, cloudy;rain  snow\nstorm", []string{"storm", "cloudy", "rain", "snow"}},
	}
	for _, tt := range tests {
		if got := ParsePrefixes(tt.raw); !slices.Equal(got, tt.want) {
			t.Errorf("ParsePrefixes(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}
