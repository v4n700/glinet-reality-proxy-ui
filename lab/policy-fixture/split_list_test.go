package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestSplitListStockInputs(t *testing.T) {
	input := "\ufeff# policy\r\nExample.COM.\r\nexample.com\r\n*.cdn.example.com\r\n198.51.100.123/24\r\n2001:db8::8\r\n"
	var output bytes.Buffer
	if err := writeSplitList(strings.NewReader(input), &output); err != nil {
		t.Fatal(err)
	}
	want := "domain example.com\ndomain *.cdn.example.com\nipv4 198.51.100.0/24\nipv6 2001:db8::8/128\n"
	if output.String() != want {
		t.Fatalf("got %q, want %q", output.String(), want)
	}
}

func TestSplitListRejectsInvalidWithoutPartialOutput(t *testing.T) {
	for _, line := range []string{"https://example.com/a", "example.com/#option=remote", "0.0.0.0/0", "::/0", "a..b", "*.invalid", "fe80::1%lan"} {
		var output bytes.Buffer
		if err := writeSplitList(strings.NewReader("example.com\n"+line+"\n"), &output); err == nil || output.Len() != 0 {
			t.Errorf("unexpected partial acceptance for %q", line)
		}
	}
}
