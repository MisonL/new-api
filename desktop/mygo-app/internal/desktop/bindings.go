package desktop

import (
	"errors"
	"net/url"
	"strings"

	"github.com/egoist/mygo"
)

const maxExternalURLLength = 4096

// ShellService is the only bridge exposed to the main window. It can open an
// http(s) URL in the system browser and nothing else.
type ShellService struct {
	open func(string) error
}

func NewShellService() *ShellService {
	return &ShellService{open: func(target string) error {
		return mygo.Shell.OpenExternal(target)
	}}
}

func (s *ShellService) OpenExternalURL(raw string) error {
	target := strings.TrimSpace(raw)
	if target == "" {
		return errors.New("empty URL")
	}
	if len(target) > maxExternalURLLength {
		return errors.New("URL is too long")
	}
	parsed, err := url.Parse(target)
	if err != nil {
		return errors.New("invalid URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("only http and https URLs can be opened")
	}
	if parsed.Host == "" {
		return errors.New("URL has no host")
	}
	open := s.open
	if open == nil {
		open = func(target string) error { return mygo.Shell.OpenExternal(target) }
	}
	return open(target)
}
