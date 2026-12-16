//go:build !windows

package desktop

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

func listListeningProcessesOnPort(port uint16) []PortProcessInfo {
	ctx, cancel := context.WithTimeout(context.Background(), serviceProcessCommandTimeout)
	defer cancel()

	output, err := exec.CommandContext(ctx, "lsof",
		"-nP", fmt.Sprintf("-iTCP:%d", port), "-sTCP:LISTEN", "-Fpcn").Output()
	if err != nil {
		return []PortProcessInfo{}
	}
	return parseLsofListeners(string(output), unixCommandLine)
}

func parseLsofListeners(stdout string, command func(uint32) string) []PortProcessInfo {
	var results []PortProcessInfo
	var pid uint32
	var havePID bool
	var name string
	var endpoints []string
	commands := map[uint32]string{}

	flush := func() {
		if !havePID {
			return
		}
		if len(endpoints) == 0 {
			endpoints = []string{""}
		}
		cmd, ok := commands[pid]
		if !ok {
			cmd = command(pid)
			commands[pid] = cmd
		}
		for _, endpoint := range endpoints {
			results = append(results, PortProcessInfo{
				PID:      pid,
				Name:     name,
				Endpoint: endpoint,
				Command:  cmd,
			})
		}
		havePID = false
		name = ""
		endpoints = nil
	}

	for _, line := range strings.Split(stdout, "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			flush()
			value, err := strconv.ParseUint(strings.TrimPrefix(line, "p"), 10, 32)
			if err != nil {
				continue
			}
			pid = uint32(value)
			havePID = true
		case strings.HasPrefix(line, "c"):
			name = strings.TrimPrefix(line, "c")
		case strings.HasPrefix(line, "n"):
			endpoints = append(endpoints, strings.TrimPrefix(line, "n"))
		}
	}
	flush()
	if results == nil {
		return []PortProcessInfo{}
	}
	return results
}

func unixCommandLine(pid uint32) string {
	ctx, cancel := context.WithTimeout(context.Background(), serviceProcessCommandTimeout)
	defer cancel()

	output, err := exec.CommandContext(ctx, "ps", "-o", "command=", "-p", strconv.FormatUint(uint64(pid), 10)).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

// openPath opens a file or directory with the system's default handler.
func openPath(target string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, target)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
