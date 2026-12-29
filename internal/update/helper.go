package update

import (
	"math"
	"strconv"
	"strings"
)

// HelperFlag 是更新助手模式的命令行标志：--apply-update=<目标 exe 绝对路径>。
// 该模式必须在单实例锁与正常启动流程之前处理（见 cmd/vlite-go/main.go）。
const HelperFlag = "--apply-update"

// HelperRequest 是更新助手进程的启动参数。
type HelperRequest struct {
	// Target 是要替换的可执行文件绝对路径（当前正在运行的 vlite.exe）。
	Target string
	// WaitPID 是旧版本主进程 pid；助手先等它退出再替换文件。0 表示不等待。
	WaitPID int
	// Token 是 LaunchApply 写下的一次性令牌，助手必须用它校验目标路径。
	Token string
}

// ParseHelperArgs 解析更新助手参数。只要出现 --apply-update（带或不带值）就返回 ok=true，
// 避免参数残缺时误走正常启动流程；具体值校验交给 RunApplyHelper。
func ParseHelperArgs(args []string) (HelperRequest, bool) {
	var req HelperRequest
	ok := false
	for _, a := range args {
		switch {
		case a == HelperFlag:
			ok = true
		case strings.HasPrefix(a, HelperFlag+"="):
			ok = true
			req.Target = strings.TrimPrefix(a, HelperFlag+"=")
		case strings.HasPrefix(a, "--update-wait-pid="):
			if n, err := strconv.ParseInt(strings.TrimPrefix(a, "--update-wait-pid="), 10, 64); err == nil && n >= 0 && n <= math.MaxUint32 {
				req.WaitPID = int(n)
			}
		case strings.HasPrefix(a, "--update-token="):
			req.Token = strings.TrimPrefix(a, "--update-token=")
		}
	}
	return req, ok
}
