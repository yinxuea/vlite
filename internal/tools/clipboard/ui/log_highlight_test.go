package clipboardui

import (
	"testing"

	s "github.com/egoist/mygo/style"

	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
)

func TestHighlightLogMessageStylesSQL(t *testing.T) {
	spans := highlightLogMessage("SELECT id AS ident FROM t WHERE n >= 100 AND s = 'abc' -- note")
	found := map[string]bool{}
	for _, sp := range spans {
		if sp.Text == "" {
			continue
		}
		if sp.Style != (s.Attr{}) {
			found[sp.Text] = true
		}
	}
	for _, want := range []string{"SELECT", "FROM", "WHERE", "AND", "AS", "100", "'abc'", "-- note"} {
		if !found[want] {
			t.Errorf("span %q should be styled; styled spans: %v", want, found)
		}
	}
	// 关键字必须是独立 span（不能整行同色）。
	if len(spans) < 5 {
		t.Fatalf("expected multiple colored spans, got %d", len(spans))
	}
	// 还原文本不能丢字符。
	joined := ""
	for _, sp := range spans {
		joined += sp.Text
	}
	if joined != "SELECT id AS ident FROM t WHERE n >= 100 AND s = 'abc' -- note" {
		t.Errorf("spans lost text: %q", joined)
	}
}

func TestLogLevelColorsDistinct(t *testing.T) {
	if logLevelColor("DEBUG") != cDebug {
		t.Error("DEBUG should use its own color, not muted gray")
	}
	if logLevelColor("DEBUG") == cMuted {
		t.Error("DEBUG must not be muted")
	}
	if logLevelColor("ERROR") != cDanger || logLevelColor("WARN") != cWarning ||
		logLevelColor("INFO") != cAccent || logLevelColor("SUCCESS") != cSuccess {
		t.Error("level colors should map to semantic tokens")
	}
}

func TestHighlightFieldsStyled(t *testing.T) {
	spans := highlightFields([]domain.LogField{{Key: "pid", Value: "12345"}, {Key: "app", Value: "demo-app"}})
	if len(spans) == 0 {
		t.Fatal("fields should produce spans")
	}
	styled := 0
	for _, sp := range spans {
		if sp.Style != (s.Attr{}) {
			styled++
		}
	}
	if styled == 0 {
		t.Error("field spans should be styled")
	}
}
