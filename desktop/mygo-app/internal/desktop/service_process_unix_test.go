//go:build !windows

package desktop

import "testing"

func TestParseLsofListeners(t *testing.T) {
	stdout := "p4242\ncnew-api\nn127.0.0.1:3999\np5252\ncother\nn*:3999\n"
	processes := parseLsofListeners(stdout, func(pid uint32) string {
		return "cmd-" + string(rune('0'+pid%10))
	})
	if len(processes) != 2 {
		t.Fatalf("processes = %d, want 2", len(processes))
	}
	if processes[0].PID != 4242 || processes[0].Name != "new-api" || processes[0].Endpoint != "127.0.0.1:3999" {
		t.Fatalf("first process = %+v", processes[0])
	}
	if processes[0].Command != "cmd-2" {
		t.Fatalf("first command = %q, want cmd-2", processes[0].Command)
	}
	if processes[1].PID != 5252 || processes[1].Name != "other" || processes[1].Endpoint != "*:3999" {
		t.Fatalf("second process = %+v", processes[1])
	}
}

func TestParseLsofListenersReturnsEmptySlice(t *testing.T) {
	processes := parseLsofListeners("", func(uint32) string { return "" })
	if processes == nil || len(processes) != 0 {
		t.Fatalf("processes = %#v, want an empty non-nil slice", processes)
	}
}

func TestParseLsofListenersEmitsEveryEndpoint(t *testing.T) {
	stdout := "p4242\ncnew-api\nn127.0.0.1:3999\nn[::1]:3999\n"
	calls := 0
	processes := parseLsofListeners(stdout, func(uint32) string {
		calls++
		return "cmd"
	})
	if len(processes) != 2 {
		t.Fatalf("processes = %d, want 2 (one per listening endpoint)", len(processes))
	}
	if processes[0].Endpoint != "127.0.0.1:3999" || processes[1].Endpoint != "[::1]:3999" {
		t.Fatalf("endpoints = %q and %q", processes[0].Endpoint, processes[1].Endpoint)
	}
	if calls != 1 {
		t.Fatalf("command lookup calls = %d, want 1 per pid", calls)
	}
}
