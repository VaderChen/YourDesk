package clientui

import (
	"regexp"
	"strings"
	"testing"
)

// 這些函式由定期輪詢呼叫；直接指定 textContent 會在內容相同時仍清掉使用者選取的文字。
func TestPolledViewsKeepSelectedText(t *testing.T) {
	data, err := assets.ReadFile("web/app.js")
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	assign := regexp.MustCompile(`\.textContent\s*=[^=]`)
	for _, name := range []string{"renderHostStatus", "renderDevice", "renderConnectionWait", "renderQuick", "renderAudioSettings", "renderRelease", "renderLocalUpdate", "renderPrelogin"} {
		_, body, found := strings.Cut(source, "\nfunction "+name+"(")
		if !found {
			t.Fatalf("找不到 %s，請同步更新此測試", name)
		}
		body, _, _ = strings.Cut(body, "\n}")
		if line := assign.FindString(body); line != "" {
			t.Errorf("%s 直接改寫文字，請改用 setText", name)
		}
	}
}
