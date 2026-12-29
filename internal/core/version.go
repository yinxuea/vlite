package core

// Version 是 VLite 的语义化版本号，也是全仓库版本号的唯一来源。
// mygo.json 的 version 必须与它一致（cmd/vlite-go/version_test.go 守卫）。
const Version = "0.1.5-2"

// BuildTag 是同一 SemVer 下的迭代序号，每批功能递增（1、2、3…），用于定位当前构建。
const BuildTag = ""

// VersionTag 返回带 v 前缀的展示用版本号（如 v0.1.1）。
func VersionTag() string { return "v" + Version }

// DisplayVersion 返回带迭代序号的展示版本号（如 v0.1.1-1），
// 侧栏底部与设置「关于」卡片用它，便于确认当前运行的是哪一批改动。
func DisplayVersion() string {
	if BuildTag == "" {
		return VersionTag()
	}
	return VersionTag() + "-" + BuildTag
}
