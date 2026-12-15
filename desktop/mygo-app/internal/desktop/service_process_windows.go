//go:build windows

package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

type windowsConnection struct {
	LocalAddress  string `json:"LocalAddress"`
	LocalPort     uint16 `json:"LocalPort"`
	OwningProcess uint32 `json:"OwningProcess"`
}

type windowsProcess struct {
	ProcessID      uint32 `json:"ProcessId"`
	Name           string `json:"Name"`
	ExecutablePath string `json:"ExecutablePath"`
	CommandLine    string `json:"CommandLine"`
}

func listListeningProcessesOnPort(port uint16) []PortProcessInfo {
	ctx, cancel := context.WithTimeout(context.Background(), serviceProcessCommandTimeout)
	defer cancel()

	raw, err := runPowerShell(ctx, fmt.Sprintf(
		"Get-NetTCPConnection -State Listen -LocalPort %d | Select-Object LocalAddress, LocalPort, OwningProcess | ConvertTo-Json -Compress",
		port))
	if err != nil {
		return []PortProcessInfo{}
	}

	results := []PortProcessInfo{}
	for _, connection := range decodeWindowsConnections(raw) {
		if connection.OwningProcess == 0 {
			continue
		}
		name, command := "", ""
		processCtx, processCancel := context.WithTimeout(context.Background(), serviceProcessCommandTimeout)
		meta, metaErr := runPowerShell(processCtx, fmt.Sprintf(
			"Get-CimInstance Win32_Process -Filter \"ProcessId = %d\" | Select-Object ProcessId, Name, ExecutablePath, CommandLine | ConvertTo-Json -Compress",
			connection.OwningProcess))
		processCancel()
		if metaErr == nil {
			if process, ok := decodeWindowsProcess(meta); ok {
				name = process.Name
				command = process.CommandLine
				if command == "" {
					command = process.ExecutablePath
				}
			}
		}

		localPort := connection.LocalPort
		if localPort == 0 {
			localPort = port
		}
		results = append(results, PortProcessInfo{
			PID:      connection.OwningProcess,
			Name:     name,
			Endpoint: formatWindowsEndpoint(connection.LocalAddress, localPort),
			Command:  command,
		})
	}
	return results
}

func formatWindowsEndpoint(address string, port uint16) string {
	if address == "" {
		address = "127.0.0.1"
	}
	return net.JoinHostPort(address, strconv.Itoa(int(port)))
}

func powerShellOutputScript(command, path string) string {
	quoted := strings.ReplaceAll(path, "'", "''")
	return command + " | Out-File -LiteralPath '" + quoted + "' -Encoding utf8 -NoNewline"
}

func runPowerShell(ctx context.Context, command string) ([]byte, error) {
	// Redirect output to a UTF-8 file: redirected stdout of Windows
	// PowerShell 5.1 uses the OEM code page, and setting Console.OutputEncoding
	// fails when the process has no console (for example in a GUI parent).
	file, err := os.CreateTemp("", "new-api-powershell-*.out")
	if err != nil {
		return nil, err
	}
	path := file.Name()
	if closeErr := file.Close(); closeErr != nil {
		_ = os.Remove(path)
		return nil, closeErr
	}
	defer func() { _ = os.Remove(path) }()

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "powershell",
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", powerShellOutputScript(command, path))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return nil, fmt.Errorf("%w: %s", err, message)
		}
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), nil
}

// ConvertTo-Json emits an array for several items and a single object for one.
func decodeWindowsConnections(raw []byte) []windowsConnection {
	var list []windowsConnection
	if err := json.Unmarshal(raw, &list); err == nil {
		return list
	}
	var one windowsConnection
	if err := json.Unmarshal(raw, &one); err == nil && one.OwningProcess != 0 {
		return []windowsConnection{one}
	}
	return nil
}

func decodeWindowsProcess(raw []byte) (windowsProcess, bool) {
	var one windowsProcess
	if err := json.Unmarshal(raw, &one); err == nil && one.ProcessID != 0 {
		return one, true
	}
	var list []windowsProcess
	if err := json.Unmarshal(raw, &list); err == nil {
		for _, item := range list {
			if item.ProcessID != 0 {
				return item, true
			}
		}
	}
	return windowsProcess{}, false
}

func openPath(target string) error {
	cmd := exec.Command("explorer.exe", strings.TrimSpace(target))
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
