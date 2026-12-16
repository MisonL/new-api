package desktop

import "strings"

type trayLabels struct {
	ShowWindow        string
	ServiceManagement string
	OpenDataDir       string
	OpenLogDir        string
	CheckUpdates      string
	Quit              string
}

func resolveLanguage(env func(string) string) string {
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		value := strings.ToLower(strings.TrimSpace(env(key)))
		if value == "" {
			continue
		}
		if strings.HasPrefix(value, "zh") {
			return "zh"
		}
		return "en"
	}
	return "en"
}

func serviceManagementWindowTitle(language string) string {
	if language == "zh" {
		return "New API 服务管理"
	}
	return "New API Service Management"
}

func labelsForLanguage(language string) trayLabels {
	if language == "zh" {
		return trayLabels{
			ShowWindow:        "显示窗口",
			ServiceManagement: "服务管理",
			OpenDataDir:       "打开数据目录",
			OpenLogDir:        "打开日志目录",
			CheckUpdates:      "检查更新",
			Quit:              "退出",
		}
	}
	return trayLabels{
		ShowWindow:        "Show Window",
		ServiceManagement: "Service Management",
		OpenDataDir:       "Open Data Directory",
		OpenLogDir:        "Open Log Directory",
		CheckUpdates:      "Check for Updates",
		Quit:              "Quit",
	}
}
