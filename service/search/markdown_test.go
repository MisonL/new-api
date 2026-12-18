// GFM 转换 golden 回归：dsh-union-search md.test.mjs 的 52 个 fixture+golden
// 字节级对照（EOL 归一为 LF）。特殊前缀 textmode- / baseurl- 分别走 text 模式
// 与带 baseUrl 的 markdown 模式（与 dsh convertFixture 约定一致）。
package search

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	goldenFixtureDir = "testdata/fetch/fixtures"
	goldenGoldenDir  = "testdata/fetch/golden"
)

// TestMarkdownGoldenSuite 逐 fixture 对照 golden。转换失败按 dsh 约定记录为
// "!! threw: <msg>" 再对照（golden 里不存在该形态，出现即失败）。
func TestMarkdownGoldenSuite(t *testing.T) {
	entries, err := os.ReadDir(goldenFixtureDir)
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".html")
		t.Run(name, func(t *testing.T) {
			htmlBytes, err := os.ReadFile(filepath.Join(goldenFixtureDir, e.Name()))
			if err != nil {
				t.Fatalf("read fixture: %v", err)
			}
			expectedBytes, err := os.ReadFile(filepath.Join(goldenGoldenDir, name+".md"))
			if err != nil {
				t.Fatalf("read golden: %v", err)
			}
			var actual string
			switch {
			case strings.HasPrefix(name, "textmode-"):
				out := extractBySelector(string(htmlBytes), "", "", "text", "")
				actual = out.markdown
			case strings.HasPrefix(name, "baseurl-"):
				out := extractBySelector(string(htmlBytes), "", "", "", "https://base.example/dir/page.html")
				actual = out.markdown
			default:
				md, err := convertHTML(string(htmlBytes))
				if err != nil {
					actual = "!! threw: " + err.Error()
				} else {
					actual = postprocessMarkdown(md)
				}
			}
			if normEOL(actual) != normEOL(string(expectedBytes)) {
				t.Errorf("golden mismatch: %s\ngot:  %q\nwant: %q", name, actual, string(expectedBytes))
			}
		})
	}
}

func normEOL(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }
