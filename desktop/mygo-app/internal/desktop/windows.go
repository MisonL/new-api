package desktop

import (
	"fmt"
	"net/url"

	"github.com/egoist/mygo"
)

const mainWindowBackground = "light-dark(#ffffff, #1e1e1e)"

func localServerURL(port uint16) string {
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

// navigationDecision keeps the console on its own origin. External http(s)
// links are handed to the system browser; other schemes are dropped.
func navigationDecision(rawURL, origin string) (allow bool, external string) {
	base, err := url.Parse(origin)
	if err != nil {
		return false, ""
	}
	target, err := url.Parse(rawURL)
	if err != nil {
		return false, ""
	}
	if target.Scheme == base.Scheme && target.Host == base.Host {
		return true, ""
	}
	if target.Scheme == "http" || target.Scheme == "https" {
		return false, rawURL
	}
	return false, ""
}

func createMainWindow(port uint16, dataDir string) *mygo.Window {
	return createMainWindowForURL(localServerURL(port)+"/", dataDir)
}

// mainWindowOrigin derives the only origin a main window may load and trust.
// The main window owns the Shell bridge, so it must stay on the local loopback
// server rather than accepting an arbitrary URL.
func mainWindowOrigin(rawURL string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	if parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == "" {
		return "", fmt.Errorf("main window URL must be the loopback HTTP server, got %q", rawURL)
	}
	return parsed.Scheme + "://" + parsed.Host, nil
}

func createMainWindowForURL(rawURL, dataDir string) *mygo.Window {
	origin, err := mainWindowOrigin(rawURL)
	if err != nil {
		panic("desktop: " + err.Error())
	}
	window := mygo.NewWindow(mygo.WindowOptions{
		Title:           "New API",
		URL:             rawURL,
		Width:           1080,
		Height:          720,
		StateKey:        "main",
		TitleBarStyle:   mygo.TitleBarHiddenInset,
		BackgroundColor: mainWindowBackground,
		Page: mygo.PageOptions{
			PreloadScript:  buildPreload(dataDir),
			TrustedOrigins: []string{origin},
		},
	})
	if page := window.Page(); page != nil {
		page.OnWillNavigate(func(event *mygo.NavigateEvent) {
			allow, external := navigationDecision(event.URL, origin)
			if allow {
				return
			}
			event.PreventDefault()
			if external != "" {
				go func() { _ = mygo.Shell.OpenExternal(external) }()
			}
		})
	}
	return window
}

func isSameOrigin(rawURL, origin string) bool {
	allow, _ := navigationDecision(rawURL, origin)
	return allow
}
