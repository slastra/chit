package server

import (
	"testing"
	"time"
)

func TestPingInterval(t *testing.T) {
	for _, tc := range []struct {
		q    string
		want time.Duration
	}{
		{"", pingEvery},
		{"soon", pingEvery},
		{"-5", pingEvery},
		{"10", pingEvery}, // shorter than the default: the default
		{"50", 50 * time.Second},
		{"240", 240 * time.Second},
		{"300", maxPing},
		{"3600", maxPing}, // longer than allowed: the longest
	} {
		if got := pingInterval(tc.q); got != tc.want {
			t.Errorf("pingInterval(%q) = %v, want %v", tc.q, got, tc.want)
		}
	}
}
