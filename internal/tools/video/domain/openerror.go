// 视频打开失败的可读分类：把底层错误翻译成具体中文原因与可操作建议。
// 纯逻辑，只依赖标准库，不触碰 MyGo / Win32，便于用构造的错误直接测试。
package domain

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// openErrorKind 是失败原因的内部枚举，决定对话框标题与建议文案。
type openErrorKind int

const (
	openErrUnknown openErrorKind = iota
	openErrEmptyPath
	openErrNotFound
	openErrPermission
	openErrEmptyOrCorrupt
	openErrEncrypted
	openErrUnsupported
	openErrRate
)

// maxErrDetailRunes 限制对话框里附带的原始错误长度，避免底层长串淹没建议。
const maxErrDetailRunes = 240

// technicalInfoPrefix 是 ExplainOpenError 附加原始错误的固定前缀，
// 供自绘对话框把技术信息拆到可折叠区，不混入正文。
const technicalInfoPrefix = "\n\n技术信息："

// ExplainOpenError 返回可直接展示给用户的中文标题与说明。
// err 为 nil 或路径为空时走兜底分类，不 panic；不修改文件系统。
func ExplainOpenError(path string, err error) (title, detail string) {
	kind := classifyOpenError(path, err)
	name := displayName(path)
	tech := technicalInfo(err)

	switch kind {
	case openErrEmptyPath:
		return "打开路径为空", "没有收到有效的视频文件路径。\n请从资源管理器重新选择视频，或把文件拖放到 VLite 窗口打开。" + tech
	case openErrNotFound:
		return "视频文件不存在",
			"找不到文件「" + name + "」，可能已被移动、重命名或删除。\n请确认路径是否正确，并回到原位置检查文件是否仍存在。" + tech
	case openErrPermission:
		return "无权读取视频文件",
			"系统拒绝读取「" + name + "」，可能是文件权限不足，或正被其他程序占用。\n请检查文件的读取权限，关闭占用该文件的程序后重试。" + tech
	case openErrEmptyOrCorrupt:
		return "视频文件为空或已损坏",
			"「" + name + "」内容为空或文件头无法解析，可能是下载不完整、传输中断或文件损坏。\n请检查文件是否完整（大小不为 0），重新下载或重新复制后再打开。" + tech
	case openErrEncrypted:
		return "视频经过加密保护，无法播放",
			"「" + name + "」是受 DRM / CENC 加密的流媒体文件（例如平台离线缓存），缺少解密密钥，系统媒体框架无法解码。\n请使用原平台客户端播放，或改用未加密的本地视频文件。" + tech
	case openErrUnsupported:
		return "不支持的视频编码或容器",
			"「" + name + "」的封装格式或视频编码不受当前系统媒体框架支持。\n请确认已安装对应解码扩展（如 HEVC / AV1 视频扩展），或转换为 MP4（H.264 + AAC）后重试。" + tech
	case openErrRate:
		return "当前倍速不受支持",
			"「" + name + "」无法以所选倍速播放，系统媒体引擎拒绝了这次速率设置。\n请将倍速调回 1× 后重新打开；若仍失败，可检查音频设备或转换为 H.264 + AAC 的 MP4 后重试。" + tech
	default:
		return "无法打开视频",
			"打开「" + name + "」时遇到未识别的错误。\n请检查文件是否完整、路径是否包含特殊字符，并查看运行目录 vlite.log 中的 ERROR 记录定位原因。" + tech
	}
}

// classifyOpenError 按错误链文本与标准库错误类型分类，不访问文件系统，
// 保证同一条错误在任何路径下都得到相同结论，便于纯逻辑测试。
func classifyOpenError(path string, err error) openErrorKind {
	if strings.TrimSpace(path) == "" {
		return openErrEmptyPath
	}
	return classifyError(err)
}

// classifyError 只按错误链分类，不依赖路径与磁盘状态。
func classifyError(err error) openErrorKind {
	text := errorChainText(err)
	lower := strings.ToLower(text)

	switch {
	case errors.Is(err, os.ErrNotExist),
		containsAny(lower, "no such file", "not exist", "file not found", "cannot find the file",
			"0x80070002", "0x80070003", "0x8007007b", "找不到", "不存在"):
		return openErrNotFound
	case errors.Is(err, os.ErrPermission),
		containsAny(lower, "access denied", "access is denied", "permission denied",
			"permission is denied", "sharing violation",
			"lock violation", "being used", "0x80070005", "0x80070020", "0x80070021",
			"拒绝访问", "权限不足", "正在使用"):
		return openErrPermission
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		containsAny(lower, "no data", "empty", "0 bytes", "corrupt", "damaged", "truncated",
			"unexpected end", "invalid data", "bad format", "malformed", "0x8007000d",
			"为空", "损坏", "不完整"):
		return openErrEmptyOrCorrupt
	case errors.Is(err, ErrEncryptedMedia),
		containsAny(lower, "encrypted", "drm", "cenc", "protected content",
			"mf_e_drm", "0xc00d3700"):
		return openErrEncrypted
	case containsAny(lower, "0xc00d36d0", "0xc00d36d2", "0xc00d36d3",
		"unsupported rate", "rate is not supported", "specified rate is not supported",
		"不支持的倍速", "不支持的速率"):
		return openErrRate
	case containsAny(lower, "no media framework", "unsupported", "not supported",
		"no decoder", "codec", "mfstartup", "no media engine", "invalidmediatype",
		"unsupportedbytestream", "codec_not_found", "0xc00d36b4", "0xc00d36b5",
		"0xc00d36c4", "0xc00d5212", "不支持", "解码", "编码"):
		return openErrUnsupported
	}
	return openErrUnknown
}

// IsUnsupportedRateError 判断错误是否属于 Media Foundation 倍速不受支持
// （MF_E_UNSUPPORTED_RATE / MF_E_REVERSE_UNSUPPORTED / MF_E_UNSUPPORTED_RATE_TRANSITION），
// 供播放器在异步报错时自动回退 1× 恢复播放，而不是直接弹窗关窗。
func IsUnsupportedRateError(err error) bool {
	if err == nil {
		return false
	}
	return classifyError(err) == openErrRate
}

// SplitTechnicalInfo 把 ExplainOpenError 返回的正文拆成「用户说明」与「技术信息」两部分；
// 无技术信息时 tech 为空。自绘对话框据此把原始错误收进可折叠区。
func SplitTechnicalInfo(detail string) (message, tech string) {
	if i := strings.Index(detail, technicalInfoPrefix); i >= 0 {
		return detail[:i], detail[i+len(technicalInfoPrefix):]
	}
	return detail, ""
}

// errorChainText 拼接整条 errors 链的文本，兼容 fmt.Errorf("%w") 包装过的底层错误。
func errorChainText(err error) string {
	if err == nil {
		return ""
	}
	var b strings.Builder
	for cur := err; cur != nil; cur = errors.Unwrap(cur) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(cur.Error())
	}
	return b.String()
}

// technicalInfo 把原始错误附在建议之后，方便用户对照 vlite.log 排障。
func technicalInfo(err error) string {
	raw := errorChainText(err)
	if raw == "" {
		return ""
	}
	r := []rune(raw)
	if len(r) > maxErrDetailRunes {
		raw = string(r[:maxErrDetailRunes]) + "…"
	}
	return technicalInfoPrefix + raw
}

// displayName 只取文件名；兼容 Windows 反斜杠路径，避免在 Unix 上跑测试时整条路径当文件名。
func displayName(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return "该文件"
	}
	return filepath.Base(strings.ReplaceAll(p, "\\", "/"))
}

// containsAny 判断小写文本是否包含任一小写关键字。
func containsAny(s string, keys ...string) bool {
	for _, k := range keys {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}
