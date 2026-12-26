package main

import (
	"strings"
	"testing"
)

func TestInput(t *testing.T) {
	valid := `{"timestamp":"2026-12-01T12:00:00Z","cpu":0,"rps":0}`
	if _, err := decode(strings.NewReader(valid)); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"{}", valid + "{}", strings.Replace(valid, "cpu", "bad", 1), strings.Replace(valid, ":0,", ":101,", 1), strings.Replace(valid, ":0}", ":-1}", 1)} {
		if _, err := decode(strings.NewReader(s)); err == nil {
			t.Fatal(s)
		}
	}
}
