package qrcode

import (
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	svg, err := SVG("https://brine-x7k2.tail1234.ts.net/pair#c=ABCD2345")
	if err != nil || !strings.HasPrefix(svg, "<svg") || !strings.Contains(svg, "M") {
		t.Fatalf("svg: %v", err)
	}
	txt, err := Text("http://192.168.1.20:7433/pair#c=ABCD2345")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(txt), "\n")
	if len(lines) < 10 || len([]rune(lines[0])) < 20 {
		t.Fatalf("text QR too small: %d lines", len(lines))
	}
}
