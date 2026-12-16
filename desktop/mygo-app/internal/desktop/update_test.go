package desktop

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
)

func TestUpdateCheckDisabledIsSilentInBackground(t *testing.T) {
	var dialogs atomic.Int32
	controller := newUpdateController(updateControllerConfig{
		Language: "en",
		Enabled:  func() bool { return false },
		Message: func(mygo.MessageOptions) (mygo.MessageResult, error) {
			dialogs.Add(1)
			return mygo.MessageResult{}, nil
		},
	})
	controller.Check(false)
	if dialogs.Load() != 0 {
		t.Fatalf("background check dialogs = %d, want 0", dialogs.Load())
	}

	var message string
	controller = newUpdateController(updateControllerConfig{
		Language: "en",
		Enabled:  func() bool { return false },
		Message: func(options mygo.MessageOptions) (mygo.MessageResult, error) {
			message = options.Message
			return mygo.MessageResult{}, nil
		},
	})
	controller.Check(true)
	if !strings.Contains(message, "not enabled") {
		t.Fatalf("interactive disabled message = %q", message)
	}
}

func TestUpdateCheckReportsUpToDateOnlyWhenInteractive(t *testing.T) {
	var dialogs atomic.Int32
	var message string
	controller := newUpdateController(updateControllerConfig{
		Language: "en",
		Enabled:  func() bool { return true },
		Check: func(context.Context) (*mygo.Update, error) {
			return nil, nil
		},
		Message: func(options mygo.MessageOptions) (mygo.MessageResult, error) {
			dialogs.Add(1)
			message = options.Message
			return mygo.MessageResult{}, nil
		},
	})

	controller.Check(false)
	if dialogs.Load() != 0 {
		t.Fatalf("background up-to-date dialogs = %d, want 0", dialogs.Load())
	}

	controller.Check(true)
	if dialogs.Load() != 1 || !strings.Contains(message, "latest") {
		t.Fatalf("interactive up-to-date dialogs = %d, message = %q", dialogs.Load(), message)
	}
}

func TestUpdateCheckLogsNetworkFailureWithoutDialog(t *testing.T) {
	var dialogs atomic.Int32
	controller := newUpdateController(updateControllerConfig{
		Language: "en",
		Enabled:  func() bool { return true },
		Check: func(context.Context) (*mygo.Update, error) {
			return nil, errors.New("dial tcp: i/o timeout")
		},
		Message: func(mygo.MessageOptions) (mygo.MessageResult, error) {
			dialogs.Add(1)
			return mygo.MessageResult{}, nil
		},
	})
	controller.Check(false)
	controller.Check(true)
	if dialogs.Load() != 1 {
		t.Fatalf("dialogs = %d, want 1 (interactive failure only)", dialogs.Load())
	}
}

func TestUpdateCheckInstallsAndRelaunchesWhenAccepted(t *testing.T) {
	var installs, relaunches atomic.Int32
	var buttons []string
	controller := newUpdateController(updateControllerConfig{
		Language: "en",
		Enabled:  func() bool { return true },
		Check: func(context.Context) (*mygo.Update, error) {
			return &mygo.Update{Version: "1.3.0", Notes: "notes"}, nil
		},
		Message: func(options mygo.MessageOptions) (mygo.MessageResult, error) {
			buttons = options.Buttons
			return mygo.MessageResult{Button: 0}, nil
		},
		Install: func(_ context.Context, update *mygo.Update, _ func(int64, int64)) error {
			installs.Add(1)
			if update.Version != "1.3.0" {
				t.Errorf("installed version = %q", update.Version)
			}
			return nil
		},
		Relaunch: func() { relaunches.Add(1) },
	})

	controller.Check(false)
	if len(buttons) != 2 || buttons[0] != "Update" || buttons[1] != "Later" {
		t.Fatalf("buttons = %v", buttons)
	}
	if installs.Load() != 1 || relaunches.Load() != 1 {
		t.Fatalf("installs = %d, relaunches = %d, want 1 and 1", installs.Load(), relaunches.Load())
	}
}

func TestUpdateCheckLaterSkipsInstall(t *testing.T) {
	var installs, relaunches atomic.Int32
	controller := newUpdateController(updateControllerConfig{
		Language: "en",
		Enabled:  func() bool { return true },
		Check: func(context.Context) (*mygo.Update, error) {
			return &mygo.Update{Version: "1.3.0"}, nil
		},
		Message: func(mygo.MessageOptions) (mygo.MessageResult, error) {
			return mygo.MessageResult{Button: 1}, nil
		},
		Install: func(context.Context, *mygo.Update, func(int64, int64)) error {
			installs.Add(1)
			return nil
		},
		Relaunch: func() { relaunches.Add(1) },
	})

	controller.Check(false)
	if installs.Load() != 0 || relaunches.Load() != 0 {
		t.Fatalf("installs = %d, relaunches = %d, want 0 and 0", installs.Load(), relaunches.Load())
	}
}

func TestUpdateInstallFailureReportsError(t *testing.T) {
	var messages []string
	controller := newUpdateController(updateControllerConfig{
		Language: "en",
		Enabled:  func() bool { return true },
		Check: func(context.Context) (*mygo.Update, error) {
			return &mygo.Update{Version: "1.3.0"}, nil
		},
		Message: func(options mygo.MessageOptions) (mygo.MessageResult, error) {
			messages = append(messages, options.Message)
			if len(messages) == 1 {
				return mygo.MessageResult{Button: 0}, nil
			}
			return mygo.MessageResult{}, nil
		},
		Install: func(context.Context, *mygo.Update, func(int64, int64)) error {
			return errors.New("signature mismatch")
		},
		Relaunch: func() { t.Fatal("a failed install must not relaunch") },
	})

	controller.Check(false)
	if len(messages) != 2 || !strings.Contains(messages[1], "signature mismatch") {
		t.Fatalf("messages = %v", messages)
	}
}
