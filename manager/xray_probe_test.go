package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestProbeInputRequiresOneSupportedProfile(t *testing.T) {
	ctx := context.Background()
	link := fixtureLink(443, "Finland")
	selected, err := readProbeProfile(ctx, strings.NewReader(link))
	if err != nil || selected.Country != "FI" || selected.Port != 443 {
		t.Fatalf("read single probe profile: %v", err)
	}
	for _, input := range []string{
		link + "\n" + fixtureLink(444, "Stockholm"),
		strings.Replace(link, "security=reality", "security=reality&allowInsecure=1", 1),
	} {
		if _, err := readProbeProfile(ctx, strings.NewReader(input)); !errors.Is(err, errFeed) {
			t.Fatalf("unexpected result for invalid probe input: %v", err)
		}
	}
}
