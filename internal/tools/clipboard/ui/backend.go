package clipboardui

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
)

// ClipboardItem 是一次剪贴板读取的标准化结果；领域层不接触 MyGo 的 transfer.Data。
type ClipboardItem struct {
	Text  string
	HTML  string
	Files []string
	PNG   []byte
}

// Empty 判断剪贴板是否无可记录内容。
func (i ClipboardItem) Empty() bool {
	return i.Text == "" && i.HTML == "" && len(i.Files) == 0 && len(i.PNG) == 0
}

// ClipboardBackend 抽象系统剪贴板访问，方便无窗口测试注入假实现。
type ClipboardBackend interface {
	Snapshot() (ClipboardItem, error)
	WriteText(text string) error
	WriteFiles(files []string) error
	WritePNG(png []byte) error
	Watch(fn func()) (func(), error)
}

// MyGoBackend 是生产实现：通过 MyGo 的 Clipboard 模块读写与监听系统剪贴板。
type MyGoBackend struct{}

// Watch 订阅系统剪贴板变化；返回取消订阅函数。
func (MyGoBackend) Watch(fn func()) (func(), error) {
	return mygo.Clipboard.OnChanged(fn), nil
}

// Snapshot 按「文件 → 图片 → 文本/HTML」优先级读取当前剪贴板，
// 先用 Formats 探测，避免对纯文本剪贴板请求大图像 representation。
func (MyGoBackend) Snapshot() (ClipboardItem, error) {
	formats := mygo.Clipboard.Formats()
	has := func(f transfer.Format) bool {
		for _, x := range formats {
			if x == f {
				return true
			}
		}
		return false
	}
	if has(transfer.FileList) || has(transfer.URIList) {
		if files, err := mygo.Clipboard.ReadFiles(); err == nil && len(files) > 0 {
			return ClipboardItem{Files: files, Text: strings.Join(files, "\n")}, nil
		}
	}
	if has(transfer.PNG) {
		if png, err := mygo.Clipboard.ReadFormat(transfer.PNG); err == nil && len(png) > 0 {
			return ClipboardItem{PNG: png}, nil
		}
	}
	var item ClipboardItem
	if has(transfer.Text) {
		if b, err := mygo.Clipboard.ReadFormat(transfer.Text); err == nil {
			item.Text = string(b)
		}
	}
	if has(transfer.HTML) {
		if b, err := mygo.Clipboard.ReadFormat(transfer.HTML); err == nil {
			item.HTML = string(b)
		}
	}
	return item, nil
}

// WriteText 把文本写回系统剪贴板。
func (MyGoBackend) WriteText(text string) error {
	return mygo.Clipboard.Write(transfer.TextData(text))
}

// WriteFiles 把文件路径列表写回系统剪贴板。
func (MyGoBackend) WriteFiles(files []string) error {
	return mygo.Clipboard.WriteFiles(files...)
}

// WritePNG 把 PNG 图片写回系统剪贴板。
func (MyGoBackend) WritePNG(png []byte) error {
	return mygo.Clipboard.Write(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, png))))
}
