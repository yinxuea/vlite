//go:build windows

// 静默设置默认程序：直接写 HKCU\...\Explorer\FileExts\<ext>\UserChoice
// 并附上 Windows 校验用的 Hash（算法与社区逆向结果一致，参考 legacy/rust 的 fta.rs）。
//
// 为什么需要：Windows 8 起，用户选择的默认程序锁在 UserChoice 键里，系统解析关联时
// 会重算 Hash，对不上就丢弃。只写 Classes\<ext> 默认值对已有 UserChoice 的类型无效。
// 写完后用 AssocQueryStringW 问系统实际由哪个可执行文件打开，确认系统采纳。
// 若系统策略拒绝（返回失败或解析结果不是本程序），调用方回退到系统设置页。
package platform

import (
	"crypto/md5"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// experience 是微软写死在 shell32 里的盐值（到 Win11 未变）。
const userChoiceExperience = "user choice set via windows user experience {d18b6dd5-6124-4341-9318-804003bafa0b}"

// minuteTicks 是 1 分钟对应的 FILETIME 单位（100ns）。
const minuteTicks = 600_000_000

// AssocStrExecutable 是 AssocQueryStringW 的 ASSOCSTR_EXECUTABLE。
const assocStrExecutable = 2

var (
	shlwapi               = windows.NewLazySystemDLL("shlwapi.dll")
	procAssocQueryStringW = shlwapi.NewProc("AssocQueryStringW")
	shell32               = windows.NewLazySystemDLL("shell32.dll")
	procSHChangeNotify    = shell32.NewProc("SHChangeNotify")
)

// notifyAssocChanged 通知资源管理器关联已变化（刷新图标与双击行为）。
func notifyAssocChanged() {
	// SHCNE_ASSOCCHANGED = 0x08000000, SHCNF_IDLIST = 0
	_, _, _ = procSHChangeNotify.Call(0x08000000, 0, 0, 0)
}

// normalizeExt 把扩展名统一成小写带前导点的形式。
func normalizeExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" {
		return ""
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return ext
}

// userChoicePath 返回某扩展名 UserChoice 键的完整路径。
func userChoicePath(ext string) string {
	return `Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\` + normalizeExt(ext) + `\UserChoice`
}

// currentUserSID 返回当前用户 SID 字符串（Hash 的输入之一）。
func currentUserSID() (string, error) {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	var p *uint16
	if err := windows.ConvertSidToStringSid(tu.User.Sid, &p); err != nil {
		return "", err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(p)))
	return windows.UTF16PtrToString(p), nil
}

// keyLastWriteTicks 读取注册表键的最后写入时间（FILETIME，100ns）。
func keyLastWriteTicks(k registry.Key) (uint64, error) {
	ki, err := k.Stat()
	if err != nil {
		return 0, err
	}
	mt := ki.ModTime()
	// 转回 FILETIME 刻度：Unix 纪元到 1601 的秒差 + 纳秒。
	sec := uint64(mt.Unix() + 11644473600)
	return sec*10000000 + uint64(mt.Nanosecond()/100), nil
}

// regdateOf 把 FILETIME 刻度向下取整到分钟并格式化成 16 位小写十六进制。
func regdateOf(ft uint64) string {
	return fmt.Sprintf("%016x", ft-ft%minuteTicks)
}

// setUserChoice 把扩展名静默设为由 progID 打开。
// 先删后建（UserChoice 键的 ACL 可能拒绝直接改值，删除受父键管辖），
// 写入后校验键时间仍在同一分钟，保证 Hash 与系统重算一致。
func setUserChoice(ext, progID string) error {
	ext = normalizeExt(ext)
	if ext == "" || progID == "" {
		return errors.New("扩展名与 ProgID 不能为空")
	}
	sid, err := currentUserSID()
	if err != nil {
		return fmt.Errorf("获取当前用户 SID 失败: %w", err)
	}
	path := userChoicePath(ext)
	_ = deleteTree(registry.CURRENT_USER, path)
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return fmt.Errorf("创建 UserChoice 键失败: %w", err)
	}
	defer k.Close()
	for i := 0; i < 4; i++ {
		ft, err := keyLastWriteTicks(k)
		if err != nil {
			return err
		}
		used := regdateOf(ft)
		hash := computeUserChoiceHash(ext, sid, progID, used)
		if err := k.SetStringValue("ProgId", progID); err != nil {
			return fmt.Errorf("写 ProgId 失败: %w", err)
		}
		if err := k.SetStringValue("Hash", hash); err != nil {
			return fmt.Errorf("写 Hash 失败: %w", err)
		}
		ft2, err := keyLastWriteTicks(k)
		if err != nil {
			return err
		}
		if regdateOf(ft2) == used {
			return nil
		}
	}
	return errors.New("UserChoice 键时间在分钟边界反复跳动，请重试")
}

// clearUserChoice 删除某扩展名的 UserChoice（不碰其它登记）。
func clearUserChoice(ext string) error {
	ext = normalizeExt(ext)
	if ext == "" {
		return nil
	}
	if err := deleteTree(registry.CURRENT_USER, userChoicePath(ext)); err != nil {
		return fmt.Errorf("删除 UserChoice 失败: %w", err)
	}
	return nil
}

// deleteTree 递归删除注册表键（不存在视为成功）。
func deleteTree(root registry.Key, path string) error {
	if err := registry.DeleteKey(root, path); err == nil || errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	k, err := registry.OpenKey(root, path, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	names, _ := k.ReadSubKeyNames(-1)
	k.Close()
	for _, n := range names {
		_ = deleteTree(root, path+`\`+n)
	}
	if err := registry.DeleteKey(root, path); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// resolvedExe 问系统：该扩展名当前实际由哪个可执行文件打开（空串表示没有关联）。
func resolvedExe(ext string) string {
	ext = normalizeExt(ext)
	if ext == "" {
		return ""
	}
	assoc, err := windows.UTF16PtrFromString(ext)
	if err != nil {
		return ""
	}
	var n uint32
	hr, _, _ := procAssocQueryStringW.Call(0, assocStrExecutable, uintptr(unsafe.Pointer(assoc)), 0, 0, uintptr(unsafe.Pointer(&n)))
	if int32(uint32(hr)) < 0 || n == 0 {
		return ""
	}
	buf := make([]uint16, n)
	hr, _, _ = procAssocQueryStringW.Call(0, assocStrExecutable, uintptr(unsafe.Pointer(assoc)), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if int32(uint32(hr)) < 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// resolvedIsOurs 判断系统当前解析该扩展名是否落到本程序（按可执行文件名判断）。
func resolvedIsOurs(ext string) bool {
	exe := strings.ToLower(resolvedExe(ext))
	if exe == "" {
		return false
	}
	base := exe
	if i := strings.LastIndexAny(base, `\/`); i >= 0 {
		base = base[i+1:]
	}
	return strings.HasPrefix(base, "vlite")
}

// ---------------------------------------------------------------- Hash 算法
// 与 legacy/rust/crates/vlite-platform/src/fta.rs 逐位一致：
// data = (ext + sid + progid + regdate + 固定盐 + "\0").ToLower() → UTF-16LE
// hash = Base64(sub1(data, md5(data)) XOR sub2(data, md5(data)))

// computeUserChoiceHash 计算 UserChoice 的 Hash 值。
func computeUserChoiceHash(ext, sid, progID, regdate string) string {
	raw := strings.ToLower(ext + sid + progID + regdate + userChoiceExperience + "\x00")
	u := utf16.Encode([]rune(raw))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		b[2*i] = byte(v)
		b[2*i+1] = byte(v >> 8)
	}
	sum := md5.Sum(b)
	a := hashSub1(b, sum)
	c := hashSub2(b, sum)
	var mixed [8]byte
	for i := range mixed {
		mixed[i] = a[i] ^ c[i]
	}
	return base64.StdEncoding.EncodeToString(mixed[:])
}

func hashDwords(b []byte) []uint32 {
	count := (len(b) >> 2) &^ 1
	out := make([]uint32, count)
	for i := 0; i < count; i++ {
		out[i] = uint32(b[i*4]) | uint32(b[i*4+1])<<8 | uint32(b[i*4+2])<<16 | uint32(b[i*4+3])<<24
	}
	return out
}

func hashDwordAt(m [16]byte, i int) uint32 {
	return uint32(m[i*4]) | uint32(m[i*4+1])<<8 | uint32(m[i*4+2])<<16 | uint32(m[i*4+3])<<24
}

func hashSub1(b []byte, md [16]byte) [8]byte {
	d := hashDwords(b)
	length := uint32(len(d))
	var out [8]byte
	if length <= 1 {
		return out
	}
	v9 := (hashDwordAt(md, 1) | 1) + 0x13DB0000
	v10 := (hashDwordAt(md, 0) | 1) + 0x69FB0000
	var v5, result uint32
	cursor := 0
	rounds := ((length - 2) >> 1) + 1
	for i := uint32(0); i < rounds; i++ {
		x := d[cursor] + result
		cursor += 2
		mixed := v10*x - 0x10FA9605*(x>>16)
		v12 := 0x79F8A395*mixed + 0x689B6B9F*(mixed>>16)
		v13 := 0xEA970001*v12 - 0x3C101569*(v12>>16)
		v14 := v13 + v5
		y := d[cursor-1] + v13
		v15 := v9*y - 0x3CE8EC25*(y>>16)
		inner := 0x59C3AF2D*v15 - 0x2232E0F1*(v15>>16)
		result = 0x1EC90001*inner + 0x35BD1EC9*(inner>>16)
		v5 = result + v14
	}
	out[0], out[1], out[2], out[3] = byte(result), byte(result>>8), byte(result>>16), byte(result>>24)
	out[4], out[5], out[6], out[7] = byte(v5), byte(v5>>8), byte(v5>>16), byte(v5>>24)
	return out
}

func hashSub2(b []byte, md [16]byte) [8]byte {
	d := hashDwords(b)
	length := uint32(len(d))
	if length <= 1 {
		return [8]byte{}
	}
	v21 := hashDwordAt(md, 0) | 1
	v22 := hashDwordAt(md, 1) | 1
	v23 := 0xB1110000 * v21
	v24 := 0x16F50000 * v22
	var v5, v7 uint32
	cursor := 0
	rounds := ((length - 2) >> 1) + 1
	for i := uint32(0); i < rounds; i++ {
		cursor += 2
		a := d[cursor-2] + v5
		v9 := a*v23 - 0x30674EEF*(v21*a>>16)
		v10 := v9 >> 16
		v11 := 0xE9B30000*v10 + 0x12CEB96D*((0x5B9F0000*v9-0x78F7A461*v10)>>16)
		v12 := 0x1D830000*v11 + 0x257E1D83*(v11>>16)
		c := v12 + d[cursor-1]
		inner := c*v24 - 0x5D8BE90B*(v22*c>>16)
		v13 := inner >> 16
		v14 := (0x96FF0000*inner - 0x2C7C6901*v13) >> 16
		tail := 0x7C932B89*v14 - 0x5C890000*v13
		v5 = 0xF2310000*v14 - 0x405B6097*(tail>>16)
		v7 += v5 + v12
	}
	var out [8]byte
	out[0], out[1], out[2], out[3] = byte(v5), byte(v5>>8), byte(v5>>16), byte(v5>>24)
	out[4], out[5], out[6], out[7] = byte(v7), byte(v7>>8), byte(v7>>16), byte(v7>>24)
	return out
}
