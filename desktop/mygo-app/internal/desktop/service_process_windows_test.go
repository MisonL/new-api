//go:build windows

package desktop

import "testing"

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
