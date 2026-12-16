package desktop

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const updateCheckTimeout = 30 * time.Second

type updateLabels struct {
	Title       string
	Available   string
	Update      string
	Later       string
	UpToDate    string
	Failed      string
	Disabled    string
	InstallFail string
}

func updateLabelsForLanguage(language string) updateLabels {
	if language == "zh" {
		return updateLabels{
			Title:       "软件更新",
			Available:   "发现新版本 %s",
			Update:      "更新",
			Later:       "稍后",
			UpToDate:    "当前已是最新版本。",
			Failed:      "检查更新失败，请稍后重试。",
			Disabled:    "当前构建未启用自动更新。",
			InstallFail: "安装更新失败：%v",
		}
	}
	return updateLabels{
		Title:       "Software Update",
		Available:   "Version %s is available",
		Update:      "Update",
		Later:       "Later",
		UpToDate:    "You are running the latest version.",
		Failed:      "Could not check for updates. Try again later.",
		Disabled:    "Automatic updates are not enabled in this build.",
		InstallFail: "Could not install the update: %v",
	}
}

type updateControllerConfig struct {
	Language string
	Enabled  func() bool
	Check    func(context.Context) (*mygo.Update, error)
	Install  func(context.Context, *mygo.Update, func(int64, int64)) error
	Relaunch func()
	Message  func(mygo.MessageOptions) (mygo.MessageResult, error)
}

type updateController struct {
	cfg updateControllerConfig

	mu       sync.Mutex
	checking bool
}

func newUpdateController(cfg updateControllerConfig) *updateController {
	if cfg.Enabled == nil {
		cfg.Enabled = mygo.Updater.Enabled
	}
	if cfg.Check == nil {
		cfg.Check = mygo.Updater.Check
	}
	if cfg.Install == nil {
		cfg.Install = func(ctx context.Context, up *mygo.Update, progress func(int64, int64)) error {
			return up.Install(ctx, progress)
		}
	}
	if cfg.Relaunch == nil {
		cfg.Relaunch = func() { mygo.App.Relaunch() }
	}
	if cfg.Message == nil {
		cfg.Message = func(options mygo.MessageOptions) (mygo.MessageResult, error) {
			return mygo.Dialog.Message(options)
		}
	}
	return &updateController{cfg: cfg}
}

// Check looks for an update. The background check stays silent on failure;
// the tray's check reports being up to date, but network errors are only
// logged so an offline machine sees no error dialog.
func (c *updateController) Check(interactive bool) {
	labels := updateLabelsForLanguage(c.cfg.Language)
	if !c.cfg.Enabled() {
		if interactive {
			c.show(labels.Title, labels.Disabled, nil)
		}
		return
	}
	c.mu.Lock()
	if c.checking {
		c.mu.Unlock()
		return
	}
	c.checking = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.checking = false
		c.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), updateCheckTimeout)
	defer cancel()
	update, err := c.cfg.Check(ctx)
	if err != nil {
		log.Printf("update check failed: %v", err)
		if interactive {
			c.show(labels.Title, labels.Failed, nil)
		}
		return
	}
	if update == nil {
		if interactive {
			c.show(labels.Title, labels.UpToDate, nil)
		}
		return
	}

	result, messageErr := c.cfg.Message(mygo.MessageOptions{
		Type:          mygo.MessageInfo,
		Title:         labels.Title,
		Message:       fmt.Sprintf(labels.Available, update.Version),
		Detail:        update.Notes,
		Buttons:       []string{labels.Update, labels.Later},
		DefaultButton: 0,
		CancelButton:  1,
	})
	if messageErr != nil {
		log.Printf("failed to show update dialog: %v", messageErr)
		return
	}
	if result.Button != 0 {
		return
	}

	installCtx, installCancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer installCancel()
	if err := c.cfg.Install(installCtx, update, nil); err != nil {
		log.Printf("update install failed: %v", err)
		c.show(labels.Title, fmt.Sprintf(labels.InstallFail, err), nil)
		return
	}
	c.cfg.Relaunch()
}

func (c *updateController) show(title, message string, buttons []string) {
	if _, err := c.cfg.Message(mygo.MessageOptions{
		Type:    mygo.MessageInfo,
		Title:   title,
		Message: message,
		Buttons: buttons,
	}); err != nil {
		log.Printf("failed to show update message: %v", err)
	}
}
