//go:build windows

package desktop

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDecodeWindowsConnectionsAcceptsArrayAndSingleObject(t *testing.T) {
	array := `[{"LocalAddress":"127.0.0.1","LocalPort":3999,"OwningProcess":42},{"LocalAddress":"::1","LocalPort":3999,"OwningProcess":43}]`
	items := decodeWindowsConnections([]byte(array))
	if len(items) != 2 || items[0].OwningProcess != 42 || items[1].LocalAddress != "::1" {
		t.Fatalf("array decode = %+v", items)
	}

	single := `{"LocalAddress":"0.0.0.0","LocalPort":3000,"OwningProcess":7}`
	items = decodeWindowsConnections([]byte(single))
	if len(items) != 1 || items[0].OwningProcess != 7 || items[0].LocalPort != 3000 {
		t.Fatalf("single decode = %+v", items)
	}

	if items := decodeWindowsConnections([]byte(`null`)); len(items) != 0 {
		t.Fatalf("null decode = %+v", items)
	}
}

func TestDecodeWindowsProcess(t *testing.T) {
	raw := `{"ProcessId":42,"Name":"new-api.exe","ExecutablePath":"C:\\Program Files\\New API\\new-api.exe","CommandLine":"new-api.exe --serve"}`
	process, ok := decodeWindowsProcess([]byte(raw))
	if !ok || process.ProcessID != 42 || process.Name != "new-api.exe" || process.CommandLine != "new-api.exe --serve" {
		t.Fatalf("process decode = %+v, ok = %v", process, ok)
	}

	if _, ok := decodeWindowsProcess([]byte(`{"ProcessId":0}`)); ok {
		t.Fatal("a zero process id must not decode")
	}
}

func TestPowerShellOutputScriptUsesUTF8File(t *testing.T) {
	script := powerShellOutputScript("Get-NetTCPConnection", `C:\tmp\it's.out`)
	if !strings.Contains(script, "Out-File -LiteralPath 'C:\\tmp\\it''s.out' -Encoding utf8 -NoNewline") {
		t.Fatalf("script = %q", script)
	}
}

func TestRunPowerShellReadsUTF8(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := runPowerShell(ctx, "Write-Output '中文路径'")
	if err != nil {
		t.Fatalf("runPowerShell returned error: %v, output: %q", err, string(out))
	}
	if !strings.Contains(string(out), "中文路径") {
		t.Fatalf("PowerShell output is not UTF-8: %q", string(out))
	}
}

func TestFormatWindowsEndpointBracketsIPv6(t *testing.T) {
	if got := formatWindowsEndpoint("::1", 3000); got != "[::1]:3000" {
		t.Fatalf("IPv6 endpoint = %q", got)
	}
	if got := formatWindowsEndpoint("127.0.0.1", 3000); got != "127.0.0.1:3000" {
		t.Fatalf("IPv4 endpoint = %q", got)
	}
	if got := formatWindowsEndpoint("", 3000); got != "127.0.0.1:3000" {
		t.Fatalf("empty address endpoint = %q", got)
	}
}
