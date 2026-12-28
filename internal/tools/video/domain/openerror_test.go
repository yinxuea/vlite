// 视频打开错误分类的纯逻辑测试：覆盖六种分类、错误包装、路径边界与文件状态兜底。
package domain

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExplainOpenErrorCategories(t *testing.T) {
	const sample = `C:\Videos\电影.mp4`
	cases := []struct {
		name       string
		path       string
		err        error
		wantTitle  string
		wantDetail []string
	}{
		{
			name:       "empty path",
			path:       "",
			err:        errors.New("video: cannot open : 0x80070002"),
			wantTitle:  "打开路径为空",
			wantDetail: []string{"重新选择视频", "拖放"},
		},
		{
			name:       "whitespace path",
			path:       "   \t ",
			err:        errors.New("boom"),
			wantTitle:  "打开路径为空",
			wantDetail: []string{"重新选择视频"},
		},
		{
			name:       "not found by os error",
			path:       sample,
			err:        fmt.Errorf("open: %w", os.ErrNotExist),
			wantTitle:  "视频文件不存在",
			wantDetail: []string{"电影.mp4", "移动、重命名或删除", "路径是否正确"},
		},
		{
			name:       "not found by hresult",
			path:       sample,
			err:        errors.New("video: cannot open file:///C:/Videos/%E7%94%B5%E5%BD%B1.mp4: 0x80070002"),
			wantTitle:  "视频文件不存在",
			wantDetail: []string{"电影.mp4", "检查文件是否仍存在"},
		},
		{
			name:       "permission denied",
			path:       sample,
			err:        fmt.Errorf("open: %w", os.ErrPermission),
			wantTitle:  "无权读取视频文件",
			wantDetail: []string{"权限不足", "占用", "关闭占用该文件的程序"},
		},
		{
			name:       "locked by sharing violation",
			path:       sample,
			err:        errors.New("video: cannot open file:///C:/Videos/a.mp4: 0x80070020"),
			wantTitle:  "无权读取视频文件",
			wantDetail: []string{"占用", "关闭占用该文件的程序"},
		},
		{
			name:       "empty data",
			path:       sample,
			err:        errors.New("video: no data"),
			wantTitle:  "视频文件为空或已损坏",
			wantDetail: []string{"大小不为 0", "重新下载"},
		},
		{
			name:       "corrupt file",
			path:       sample,
			err:        fmt.Errorf("decode: %w", io.ErrUnexpectedEOF),
			wantTitle:  "视频文件为空或已损坏",
			wantDetail: []string{"下载不完整", "检查文件是否完整"},
		},
		{
			name:       "unsupported codec hresult",
			path:       sample,
			err:        errors.New("video: cannot open file:///C:/Videos/a.mkv: 0xc00d36c4"),
			wantTitle:  "不支持的视频编码或容器",
			wantDetail: []string{"解码扩展", "MP4", "电影.mp4"},
		},
		{
			name:       "no media framework",
			path:       sample,
			err:        errors.New("video: the system has no media framework that plays video"),
			wantTitle:  "不支持的视频编码或容器",
			wantDetail: []string{"媒体框架", "解码扩展"},
		},
		{
			name:       "chinese unsupported message",
			path:       sample,
			err:        errors.New("不支持的编码格式"),
			wantTitle:  "不支持的视频编码或容器",
			wantDetail: []string{"转换", "解码扩展"},
		},
		{
			name:       "unsupported playback rate",
			path:       sample,
			err:        errors.New("video: Media Foundation could not play the video (error 4, 0xc00d36d0)"),
			wantTitle:  "当前倍速不受支持",
			wantDetail: []string{"电影.mp4", "1×", "0xc00d36d0"},
		},
		{
			name:       "unknown error",
			path:       sample,
			err:        errors.New("video: IMFMediaEngineClassFactory.CreateInstance: 0x80004005"),
			wantTitle:  "无法打开视频",
			wantDetail: []string{"vlite.log", "ERROR", "0x80004005"},
		},
		{
			name:       "nil error",
			path:       sample,
			err:        nil,
			wantTitle:  "无法打开视频",
			wantDetail: []string{"电影.mp4", "vlite.log"},
		},
		{
			name:       "unix path basename",
			path:       "/home/u/测试.avi",
			err:        errors.New("unsupported format"),
			wantTitle:  "不支持的视频编码或容器",
			wantDetail: []string{"测试.avi"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			title, detail := ExplainOpenError(tc.path, tc.err)
			if title != tc.wantTitle {
				t.Errorf("title = %q, want %q", title, tc.wantTitle)
			}
			for _, want := range tc.wantDetail {
				if !strings.Contains(detail, want) {
					t.Errorf("detail missing %q: %s", want, detail)
				}
			}
			// 不再出现笼统的「系统可能缺少该编码的解码扩展」。
			if strings.Contains(detail, "系统可能缺少该编码的解码扩展") {
				t.Errorf("detail still contains generic suggestion: %s", detail)
			}
		})
	}
}

// 错误链包装：首选错误文本里的明确特征，而不是最外层包装的模糊措辞。
func TestExplainOpenErrorWrappedChain(t *testing.T) {
	inner := fmt.Errorf("video: cannot open file:///C:/a.mp4: %w", os.ErrPermission)
	err := fmt.Errorf("打开失败: %w", inner)
	title, _ := ExplainOpenError(`C:\a.mp4`, err)
	if title != "无权读取视频文件" {
		t.Errorf("wrapped permission error = %q", title)
	}
}

// 更多底层错误字符串与 HRESULT 的特征覆盖；同一错误换路径分类不变（纯逻辑，不依赖磁盘）。
func TestExplainOpenErrorPatternsArePathIndependent(t *testing.T) {
	cases := []struct {
		err   error
		title string
	}{
		{errors.New("open C:\\x.mp4: The system cannot find the file specified."), "视频文件不存在"},
		{errors.New("video: cannot open file:///C:/x.mp4: 0x80070003"), "视频文件不存在"},
		{errors.New("video: cannot open file:///C:/x.mp4: 0x80070005"), "无权读取视频文件"},
		{errors.New("open C:\\x.mp4: Access is denied."), "无权读取视频文件"},
		{errors.New("file is empty (0 bytes)"), "视频文件为空或已损坏"},
		{errors.New("video: cannot open the video: 0x8007000d"), "视频文件为空或已损坏"},
		{errors.New("文件已损坏，无法解析"), "视频文件为空或已损坏"},
		{errors.New("video: cannot open file:///C:/x.mkv: 0xc00d5212"), "不支持的视频编码或容器"},
		{errors.New("video: MFStartup: 0xc00d36c4"), "不支持的视频编码或容器"},
		{errors.New("video: cannot open the video: 0x80004005"), "无法打开视频"},
	}
	paths := []string{`C:\Videos\不存在.mp4`, filepath.Join(t.TempDir(), "真实存在.mp4"), ""}
	for _, path := range paths {
		// 空路径统一归为「打开路径为空」，其余路径分类应与磁盘状态无关。
		for _, tc := range cases {
			title, _ := ExplainOpenError(path, tc.err)
			want := tc.title
			if path == "" {
				want = "打开路径为空"
			}
			if title != want {
				t.Errorf("path=%q err=%v: title=%q want %q", path, tc.err, title, want)
			}
		}
	}
}

// 超长原始错误被截断，避免对话框内容失去重点。
func TestExplainOpenErrorTruncatesTechnicalInfo(t *testing.T) {
	long := strings.Repeat("x", 1000)
	_, detail := ExplainOpenError(`C:\a.mp4`, errors.New(long))
	if strings.Contains(detail, long) {
		t.Error("technical info should be truncated")
	}
	if !strings.Contains(detail, "…") {
		t.Error("truncated technical info should end with ellipsis")
	}
}

// 速率错误识别与技术信息拆分：供播放器自动回退 1× 与自绘对话框折叠原始错误。
func TestUnsupportedRateAndSplitTechnicalInfo(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("video: Media Foundation could not play the video (error 4, 0xc00d36d0)"), true},
		{errors.New("MF_E_UNSUPPORTED_RATE_TRANSITION: 0xc00d36d3"), true},
		{fmt.Errorf("wrap: %w", errors.New("The specified rate is not supported")), true},
		{errors.New("video: cannot open file:///C:/a.mp4: 0xc00d36c4"), false},
	}
	for _, tc := range cases {
		if got := IsUnsupportedRateError(tc.err); got != tc.want {
			t.Errorf("IsUnsupportedRateError(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
	_, full := ExplainOpenError(`C:\a.mp4`, errors.New("0xc00d36d0"))
	msg, tech := SplitTechnicalInfo(full)
	if strings.Contains(msg, "技术信息") || !strings.Contains(msg, "倍速") {
		t.Errorf("unexpected message part: %q", msg)
	}
	if !strings.Contains(tech, "0xc00d36d0") {
		t.Errorf("missing technical part: %q", tech)
	}
	plainMsg, plainTech := SplitTechnicalInfo("没有技术信息的正文")
	if plainMsg != "没有技术信息的正文" || plainTech != "" {
		t.Errorf("plain split = %q, %q", plainMsg, plainTech)
	}
}
