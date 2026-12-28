// Package dialog 提供底座与工具共用的 Fluent 风格自绘提示窗。
// 替代系统原生 MessageBox：标题与正文分层、原始错误收进可折叠区，
// 颜色/字号/圆角统一走 internal/fluent 语义令牌。
package dialog

// Kind 是提示的语义级别，决定图标与强调色。
type Kind int

const (
	Info Kind = iota
	Warning
	Error
)

// Message 是一次提示的内容；纯数据，不依赖 MyGo，便于构造与测试。
type Message struct {
	Title       string
	Detail      string
	Technical   string // 原始错误等技术信息，默认折叠，不淹没正文
	Kind        Kind
	ActionLabel string // 可选次按钮文案，如「查看日志」
	OnAction    func() // 次按钮回调；为空则不显示次按钮
}

// HasTechnical 报告是否存在可展开的技术信息。
func (m Message) HasTechnical() bool { return m.Technical != "" }

// HasAction 报告是否存在可执行的次按钮。
func (m Message) HasAction() bool { return m.ActionLabel != "" && m.OnAction != nil }
