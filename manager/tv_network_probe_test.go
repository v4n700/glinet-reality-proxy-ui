package main

import (
	"strings"
	"testing"
)

func TestPublicWatchStatusReportsOnlyPlayability(t *testing.T) {
	tests := []struct{ html, expected string }{
		{`<script>var ytInitialPlayerResponse = {"playabilityStatus":{"status":"OK"}};</script>`, "playable"},
		{`<p>ytInitialPlayerResponse</p><script>var ytInitialPlayerResponse={"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"private response"}};</script>`, "sign-in-required"},
		{`<script>var ytInitialPlayerResponse={"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm you’re not a bot"}};</script>`, "bot-check"},
		{`<script>var ytInitialPlayerResponse={"playabilityStatus":{"status":"ERROR"}};</script>`, "unavailable"},
		{`<script>var ytInitialPlayerResponse={"playabilityStatus":{"status":"private response"}};</script>`, "unknown"},
	}
	for _, test := range tests {
		if got := publicWatchStatus(strings.NewReader(test.html)); got != test.expected {
			t.Errorf("got %q, want %q", got, test.expected)
		}
	}
}
