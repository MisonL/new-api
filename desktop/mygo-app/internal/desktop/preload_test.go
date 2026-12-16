package desktop

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildPreloadEscapesDataDir(t *testing.T) {
	dataDir := "/Users/tester/\"quoted\"/back\\slash/中文目录"
	script := buildPreload(dataDir)
	encoded, err := json.Marshal(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, string(encoded)) {
		t.Fatalf("preload does not contain the JSON-encoded data directory:\n%s", script)
	}
	for _, want := range []string{
		"isDesktopApp: true",
		`platform: "mygo"`,
		`serviceManagementUrl: "newapi-service://localhost/index.html"`,
		`serviceManagementProtocol: "newapi-service"`,
		`window.mygo.call("Shell.OpenExternalURL"`,
		"missing external url",
		"__NEW_API_DESKTOP_RUNTIME__",
		"Object.freeze",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("preload is missing %q:\n%s", want, script)
		}
	}
}
