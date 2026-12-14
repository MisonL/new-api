package desktop

import (
	"encoding/json"
	"fmt"
)

// buildPreload returns the JavaScript that runs before the console page's own
// scripts. It exposes a frozen, read-only runtime object backed by the single
// Shell bridge.
func buildPreload(dataDir string) string {
	encodedDataDir, err := json.Marshal(dataDir)
	if err != nil {
		encodedDataDir = []byte(`""`)
	}
	return fmt.Sprintf(`(() => {
  const runtime = Object.freeze({
    isDesktopApp: true,
    platform: "mygo",
    dataDir: %s,
    serviceManagementUrl: "newapi-service://localhost/index.html",
    serviceManagementProtocol: "newapi-service",
    openExternalUrl: (url) => window.mygo.call("Shell.OpenExternalURL", String(url || "").trim()),
  });
  Object.defineProperty(window, "__NEW_API_DESKTOP_RUNTIME__", {
    value: runtime,
    configurable: false,
    writable: false,
  });
})();`, encodedDataDir)
}
