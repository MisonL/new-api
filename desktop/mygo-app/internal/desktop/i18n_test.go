package desktop

import "testing"

func TestResolveLanguage(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "zh LC_ALL", env: map[string]string{"LC_ALL": "zh_CN.UTF-8"}, want: "zh"},
		{name: "zh LANG", env: map[string]string{"LANG": "zh_TW.UTF-8"}, want: "zh"},
		{name: "en", env: map[string]string{"LANG": "en_US.UTF-8"}, want: "en"},
		{name: "LC_ALL wins", env: map[string]string{"LC_ALL": "en_US.UTF-8", "LANG": "zh_CN.UTF-8"}, want: "en"},
		{name: "empty LC_ALL falls through", env: map[string]string{"LC_ALL": "", "LANG": "zh_CN.UTF-8"}, want: "zh"},
		{name: "no environment", env: nil, want: "en"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveLanguage(envFrom(tt.env)); got != tt.want {
				t.Fatalf("resolveLanguage = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLabelsForLanguage(t *testing.T) {
	zh := labelsForLanguage("zh")
	if zh.ShowWindow != "显示窗口" || zh.ServiceManagement != "服务管理" || zh.Quit != "退出" {
		t.Fatalf("unexpected Chinese labels: %+v", zh)
	}
	en := labelsForLanguage("en")
	if en.ShowWindow != "Show Window" || en.ServiceManagement != "Service Management" || en.Quit != "Quit" {
		t.Fatalf("unexpected English labels: %+v", en)
	}
}
