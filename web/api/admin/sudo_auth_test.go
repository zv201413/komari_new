package admin

import (
	"testing"
	"time"
)

func TestParseSudoDuration(t *testing.T) {
	for _, tt := range []struct {
		input     string
		duration  time.Duration
		singleUse bool
	}{
		{"", 10 * time.Second, true},
		{" ", 10 * time.Second, true},
		{"always", 10 * time.Second, true},
		{"1m", time.Minute, false},
		{"90m", 90 * time.Minute, false},
		{"1h", time.Hour, false},
		{"3h", 3 * time.Hour, false},
		{"24h", 24 * time.Hour, false},
		{"48h", 48 * time.Hour, false},
		{"2562047h", 2562047 * time.Hour, false},
	} {
		t.Run(tt.input, func(t *testing.T) {
			duration, singleUse, err := parseSudoDuration(tt.input)
			if err != nil || duration != tt.duration || singleUse != tt.singleUse {
				t.Fatalf("got (%v, %v, %v), want (%v, %v, nil)", duration, singleUse, err, tt.duration, tt.singleUse)
			}
		})
	}
	for _, invalid := range []string{"0m", "0h", "-1m", "+1h", "1.5h", "1h30m", "30s", "1d", "1", "abc", "2562048h", "999999999999999999999m"} {
		t.Run(invalid, func(t *testing.T) {
			if _, _, err := parseSudoDuration(invalid); err == nil {
				t.Fatalf("accepted invalid duration %q", invalid)
			}
		})
	}
}
