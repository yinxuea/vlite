package clipboardui

import (
	"os"

	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
)

// WriteEntry 把一条历史写回系统剪贴板；完整窗口与快选小窗共用同一恢复逻辑。
func WriteEntry(backend ClipboardBackend, dataDir string, e *domain.Entry) error {
	if backend == nil || e == nil {
		return os.ErrInvalid
	}
	switch e.Kind {
	case domain.KindFiles:
		if len(e.Files) == 0 {
			return backend.WriteText(e.Text)
		}
		return backend.WriteFiles(e.Files)
	case domain.KindImage:
		path := store.ImagePath(dataDir, e.ImageFile)
		if path == "" {
			return os.ErrNotExist
		}
		png, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if len(png) == 0 {
			return os.ErrNotExist
		}
		return backend.WritePNG(png)
	default:
		return backend.WriteText(e.Text)
	}
}

func joinLines(lines []string) string {
	out := ""
	for i, l := range lines {
		if i > 0 {
			out += "\n"
		}
		out += l
	}
	return out
}
