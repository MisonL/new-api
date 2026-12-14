package desktop

import (
	"errors"
	"strings"
	"testing"
)

func TestShellServiceRejectsUnsafeURLs(t *testing.T) {
	opened := 0
	service := &ShellService{open: func(string) error { opened++; return nil }}
	for _, raw := range []string{
		"",
		"   ",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"ftp://example.com/file",
		"http://",
		"https://",
		strings.Repeat("a", maxExternalURLLength+1),
	} {
		t.Run(raw, func(t *testing.T) {
			if err := service.OpenExternalURL(raw); err == nil {
				t.Fatalf("%q must be rejected", raw)
			}
		})
	}
	if opened != 0 {
		t.Fatalf("opener was called %d times for rejected URLs", opened)
	}
}

func TestShellServiceOpensHTTPAndHTTPS(t *testing.T) {
	var opened []string
	service := &ShellService{open: func(target string) error {
		opened = append(opened, target)
		return nil
	}}
	for _, raw := range []string{"  https://example.com/a?b=c  ", "http://127.0.0.1:3000/console"} {
		if err := service.OpenExternalURL(raw); err != nil {
			t.Fatalf("OpenExternalURL(%q) returned error: %v", raw, err)
		}
	}
	if len(opened) != 2 {
		t.Fatalf("opened %d URLs, want 2", len(opened))
	}
	if opened[0] != "https://example.com/a?b=c" {
		t.Fatalf("trimmed URL = %q", opened[0])
	}
}

func TestShellServicePropagatesOpenerError(t *testing.T) {
	want := errors.New("no browser")
	service := &ShellService{open: func(string) error { return want }}
	if err := service.OpenExternalURL("https://example.com"); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}
