//go:build windows

// Package platform 的文件关联注册：只写 HKCU（无需管理员）。
// 注册 ProgID / command / OpenWithProgids 后，用 UserChoice（含校验 Hash，
// 见 fta_windows.go）静默把默认程序设为 VLite；写入后通过 AssocQueryStringW
// 验证系统是否采纳。若系统策略拒绝，调用方可回退到系统设置页由用户确认。
package platform

import (
	"debug/pe"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/yinxuea/vlite-go/internal/platform/comutil"
)

const (
	// windowsSubsystemGUI 是 PE 可选头里的 IMAGE_SUBSYSTEM_WINDOWS_GUI。
	windowsSubsystemGUI = 2

	// assocMarkerKey / assocMarkerValue 记录最近一次成功注册所写的 exe 路径，
	// 用于启动时「一次性静默注册」判定，避免每次启动都改写用户默认程序。
	// assocOptOutValue 在用户显式「移除注册」后置 1，后续启动不再自动抢回。
	assocMarkerKey   = `Software\VLite`
	assocMarkerValue = "AssocRegisteredExe"
	assocOptOutValue = "AssocOptOut"
)

// COM GUIDs（来自 Windows SDK ShObjIdl.h）。
var (
	clsidAssocUI = comutil.GUID{D1: 0x1968106d, D2: 0xf3b5, D3: 0x44cf, D4: [8]byte{0x89, 0x0e, 0x11, 0x6f, 0xcb, 0x9e, 0xce, 0xf1}}
	iidAssocUI   = comutil.GUID{D1: 0x1f76a169, D2: 0xf994, D3: 0x40ac, D4: [8]byte{0x8f, 0xc8, 0x09, 0x59, 0xe8, 0x87, 0x47, 0x10}}
)

const (
	capabilitiesKey = `Software\VLite.Capabilities`
	registeredName  = "VLite"
)

// AssocRegistration 描述一个工具的关联注册：ProgID + 扩展名 + 显示名。
type AssocRegistration struct {
	ProgID      string
	Extensions  []string
	DisplayName string
}

// ExeIsGUI 判断 exePath 是否链接为 Windows GUI 子系统。
// 控制台子系统程序被资源管理器双击时会弹出黑色命令行窗口，因此绝不能
// 把它写进文件关联的 open 命令（开发期的 go run / go build 默认产物就是控制台）。
func ExeIsGUI(exePath string) (bool, error) {
	f, err := pe.Open(exePath)
	if err != nil {
		return false, fmt.Errorf("读取 PE 头失败: %w", err)
	}
	defer f.Close()
	switch oh := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		return oh.Subsystem == windowsSubsystemGUI, nil
	case *pe.OptionalHeader32:
		return oh.Subsystem == windowsSubsystemGUI, nil
	default:
		return false, errors.New("无法识别 PE 可选头")
	}
}

// RegistrationMarker 返回上次成功注册时记录的 exe 路径（没有记录则为空）。
func RegistrationMarker() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, assocMarkerKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(assocMarkerValue)
	return v
}

// RegistrationOptedOut 判断用户是否显式「移除注册」过；是则启动时不再自动注册。
func RegistrationOptedOut() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, assocMarkerKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(assocOptOutValue)
	return v == "1"
}

// AutoRegistrationDone 判断当前 exe 是否已经完成过启动自动注册。
// 只看 marker 而不看单个扩展名状态：用户之后在工具页手动「还原」或「移除注册」
// 不应在下次启动时被自动注册重新覆盖。
func AutoRegistrationDone(exePath string) bool {
	abs, err := filepath.Abs(exePath)
	if err != nil {
		return false
	}
	return strings.EqualFold(RegistrationMarker(), abs)
}

func markRegistered(exe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, assocMarkerKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue(assocMarkerValue, exe); err != nil {
		return err
	}
	_ = k.DeleteValue(assocOptOutValue)
	return nil
}

func markOptedOut() {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, assocMarkerKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	_ = k.SetStringValue(assocOptOutValue, "1")
}

// RegistrationHealthy 校验当前 exe 的 ProgID 打开命令与能力登记是否完整，
// 用于在 marker 命中后区分「正常已注册」与「注册项被删坏」。
// 不检查逐扩展名的 Classes 默认值：用户手动「还原」单个扩展名后不应触发重写。
func RegistrationHealthy(tools []AssocRegistration) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return false
	}
	caps, err := registry.OpenKey(registry.CURRENT_USER, capabilitiesKey+`\FileAssociations`, registry.QUERY_VALUE)
	if err == nil {
		defer caps.Close()
	} else {
		return false
	}
	for _, t := range tools {
		if t.ProgID == "" {
			continue
		}
		k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Classes\`+t.ProgID+`\shell\open\command`, registry.QUERY_VALUE)
		if err != nil {
			return false
		}
		cmd, _, _ := k.GetStringValue("")
		k.Close()
		if cmd != assocCommand(exe, t.ProgID) {
			return false
		}
		for _, ext := range t.Extensions {
			e := normalizeExt(ext)
			if e == "" {
				continue
			}
			prog, _, _ := caps.GetStringValue(e)
			if !strings.EqualFold(prog, t.ProgID) {
				return false
			}
		}
	}
	return true
}

// RepairAssociations 只修复 ProgID 打开命令、图标与能力登记，不写 UserChoice、
// 不改 Classes\<ext> 默认值：用户已选好的默认程序与手动还原过的类型保持原样。
func RepairAssociations(tools []AssocRegistration) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	gui, err := ExeIsGUI(exe)
	if err != nil {
		return err
	}
	if !gui {
		return errors.New("当前程序是控制台子系统构建（双击会弹出命令行窗口），已拒绝写入文件关联")
	}
	if err := installCapabilities(exe); err != nil {
		return err
	}
	caps, err := registry.OpenKey(registry.CURRENT_USER, capabilitiesKey+`\FileAssociations`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer caps.Close()
	for _, t := range tools {
		if t.ProgID == "" {
			continue
		}
		if err := installProgID(t, exe); err != nil {
			return err
		}
		for _, ext := range t.Extensions {
			e := normalizeExt(ext)
			if e == "" {
				continue
			}
			if err := caps.SetStringValue(e, t.ProgID); err != nil {
				return err
			}
		}
	}
	registerCapabilitiesApp()
	return markRegistered(exe)
}

// assocCommand 生成 ProgID 的 open 命令：只直接启动 GUI exe，不经过 cmd.exe。
func assocCommand(exe, progID string) string {
	return fmt.Sprintf(`"%s" %s "%%1"`, exe, progID)
}

// RegisterAssociations 注册工具的文件关联（HKCU）：写 ProgID / command /
// OpenWithProgids / Capabilities / RegisteredApplications，并静默写入 UserChoice
// 让这些扩展名立即由本程序打开。返回的 map 是 ext（带前导点）→ 接管前的默认
// ProgID（可能为空串，表示原本没有可还原的默认程序），供配置备份、日后还原。
func RegisterAssociations(tools []AssocRegistration) (map[string]string, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return nil, err
	}
	gui, err := ExeIsGUI(exe)
	if err != nil {
		return nil, err
	}
	if !gui {
		return nil, errors.New("当前程序是控制台子系统构建（双击会弹出命令行窗口），已拒绝写入文件关联；请改用 GUI 构建（如 scripts/build_release.ps1 或 mygo build）")
	}
	previous := map[string]string{}
	if err := installCapabilities(exe); err != nil {
		return nil, err
	}
	for _, t := range tools {
		if err := installTool(t, exe, previous); err != nil {
			return nil, err
		}
	}
	// 让系统设置页能找到本应用
	if err := registerCapabilitiesApp(); err != nil {
		return nil, err
	}
	// 静默设为默认：逐类型写 UserChoice，写入失败的留给调用方回退到系统设置页。
	for _, t := range tools {
		for _, ext := range t.Extensions {
			if e := normalizeExt(ext); e != "" {
				_ = setUserChoice(e, t.ProgID)
			}
		}
	}
	if err := markRegistered(exe); err != nil {
		return nil, fmt.Errorf("记录文件关联注册标记失败: %w", err)
	}
	notifyAssocChanged()
	return previous, nil
}

func installCapabilities(exe string) error {
	caps, _, err := registry.CreateKey(registry.CURRENT_USER, capabilitiesKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer caps.Close()
	if err := caps.SetStringValue("ApplicationName", "VLite"); err != nil {
		return err
	}
	if err := caps.SetStringValue("ApplicationDescription", "轻量、可扩展的 Windows 工具底座"); err != nil {
		return err
	}
	if err := caps.SetStringValue("ApplicationIcon", exe+",0"); err != nil {
		return err
	}
	assocs, _, err := registry.CreateKey(caps, "FileAssociations", registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer assocs.Close()
	// 能力登记由各 installTool 写入具体扩展名
	return nil
}

// registerCapabilitiesApp 把本应用登记到系统「默认应用」页面的应用列表。
func registerCapabilitiesApp() error {
	apps, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\RegisteredApplications`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer apps.Close()
	return apps.SetStringValue(registeredName, capabilitiesKey)
}

// installProgID 写入 ProgID 自身的打开命令、图标与描述（不涉及具体扩展名）。
func installProgID(t AssocRegistration, exe string) error {
	// shell\open\command："exe" <ProgID> "%1"
	cmd, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+t.ProgID+`\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	if err := cmd.SetStringValue("", assocCommand(exe, t.ProgID)); err != nil {
		cmd.Close()
		return fmt.Errorf("写入 %s 打开命令失败: %w", t.ProgID, err)
	}
	cmd.Close()
	// DefaultIcon
	icon, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+t.ProgID+`\DefaultIcon`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	if err := icon.SetStringValue("", exe+",0"); err != nil {
		icon.Close()
		return err
	}
	icon.Close()
	// ProgID 描述
	desc, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+t.ProgID, registry.SET_VALUE)
	if err != nil {
		return err
	}
	if err := desc.SetStringValue("", t.DisplayName); err != nil {
		desc.Close()
		return err
	}
	desc.Close()
	return nil
}

func installTool(t AssocRegistration, exe string, previous map[string]string) error {
	if t.ProgID == "" {
		return errors.New("ProgID 不能为空")
	}
	if err := installProgID(t, exe); err != nil {
		return err
	}

	assocs, err := registry.OpenKey(registry.CURRENT_USER, capabilitiesKey+`\FileAssociations`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer assocs.Close()

	for _, ext := range t.Extensions {
		ext = strings.ToLower(strings.TrimPrefix(ext, "."))
		if ext == "" {
			continue
		}
		extKey := "." + ext
		if err := assocs.SetStringValue(extKey, t.ProgID); err != nil {
			return fmt.Errorf("写入能力登记 %s 失败: %w", extKey, err)
		}
		// 覆盖前先记下接管前的默认 ProgID，作为日后「还原」的依据。
		// 跳过我们自己的 ProgID：否则重复注册会把备份覆盖成 VLite.Image，无从还原。
		if _, exists := previous[extKey]; !exists {
			prev := currentDefaultOf(ext, t.ProgID)
			if !strings.EqualFold(prev, t.ProgID) {
				previous[extKey] = prev
			} else {
				previous[extKey] = ""
			}
		}
		// 默认 ProgID：写入 Classes\<ext> 默认值（UserChoice 缺失时系统回落到它）。
		k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+extKey, registry.SET_VALUE)
		if err != nil {
			return fmt.Errorf("写入 %s 默认程序失败: %w", extKey, err)
		}
		if err := k.SetStringValue("", t.ProgID); err != nil {
			k.Close()
			return fmt.Errorf("写入 %s 默认程序失败: %w", extKey, err)
		}
		k.Close()
		// 出现在“打开方式”列表
		ow, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+extKey+`\OpenWithProgids`, registry.SET_VALUE)
		if err != nil {
			return fmt.Errorf("写入 %s OpenWithProgids 失败: %w", extKey, err)
		}
		if err := ow.SetStringValue(t.ProgID, ""); err != nil {
			ow.Close()
			return fmt.Errorf("写入 %s OpenWithProgids 失败: %w", extKey, err)
		}
		ow.Close()
	}
	return nil
}

// currentDefaultOf 读取某扩展名当前系统采纳的默认 ProgID（UserChoice 优先，
// 其次 HKCU/HKLM 的 Classes 默认值），并排除我们自己（ours）避免把备份写成自己。
func currentDefaultOf(ext, ours string) string {
	ext = strings.TrimPrefix(strings.ToLower(ext), ".")
	st := QueryAssocStatus([]string{ext})[ext]
	if st.HasUserChoice && !strings.EqualFold(st.UserChoiceID, ours) {
		return st.UserChoiceID
	}
	if st.DefaultProgID != "" && !strings.EqualFold(st.DefaultProgID, ours) {
		return st.DefaultProgID
	}
	if st.SystemDefault != "" && !strings.EqualFold(st.SystemDefault, ours) {
		return st.SystemDefault
	}
	return ""
}

// AssocStatus 是某个扩展名的真实关联状态（从注册表读回，不是配置缓存）。
type AssocStatus struct {
	DefaultProgID string // HKCU\Software\Classes\<ext> 的默认值
	SystemDefault string // HKLM\Software\Classes\<ext> 的默认值（机器级回落）
	HasUserChoice bool   // 存在 UserChoice（系统以它为准）
	UserChoiceID  string // UserChoice 的 ProgID
}

// QueryAssocStatus 读取扩展名的真实关联状态。
func QueryAssocStatus(exts []string) map[string]AssocStatus {
	out := map[string]AssocStatus{}
	for _, ext := range exts {
		ext = strings.ToLower(strings.TrimPrefix(ext, "."))
		if ext == "" {
			continue
		}
		st := AssocStatus{}
		if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Classes\.`+ext, registry.QUERY_VALUE); err == nil {
			st.DefaultProgID, _, _ = k.GetStringValue("")
			k.Close()
		}
		if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Classes\.`+ext, registry.QUERY_VALUE); err == nil {
			st.SystemDefault, _, _ = k.GetStringValue("")
			k.Close()
		}
		// UserChoice 是 Windows 锁定的用户选择，真实位置在 Explorer\FileExts 下，
		// 而不是 Software\Classes\.ext\UserChoice（后者不存在，导致占用状态永远检测不到）。
		// 有 UserChoice 时系统以它为准，Classes 默认值会被忽略。
		if k, err := registry.OpenKey(registry.CURRENT_USER,
			`Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\.`+ext+`\UserChoice`, registry.QUERY_VALUE); err == nil {
			st.HasUserChoice = true
			st.UserChoiceID, _, _ = k.GetStringValue("ProgId")
			k.Close()
		}
		out[ext] = st
	}
	return out
}

// IsOurDefault 判断某扩展名是否已经由 progID 接管（UserChoice 优先，否则看 Classes 默认值）。
func IsOurDefault(st AssocStatus, progID string) bool {
	if st.HasUserChoice {
		return strings.EqualFold(st.UserChoiceID, progID)
	}
	return st.DefaultProgID != "" && strings.EqualFold(st.DefaultProgID, progID)
}

// SetDefaultAssociations 静默把一组扩展名设为由 progID 打开（写 UserChoice + 校验）。
// 返回未被系统采纳的扩展名列表（空表示全部成功）。调用方在非空时可回退系统设置页。
func SetDefaultAssociations(progID string, exts []string) []string {
	var failed []string
	if progID == "" {
		return append(failed, exts...)
	}
	changed := false
	for _, ext := range exts {
		e := normalizeExt(ext)
		if e == "" {
			continue
		}
		if err := setUserChoice(e, progID); err != nil {
			failed = append(failed, e)
			continue
		}
		if !resolvedIsOurs(e) {
			failed = append(failed, e)
			continue
		}
		changed = true
	}
	if changed {
		notifyAssocChanged()
	}
	return failed
}

// OpenDefaultApps 打开 Windows「设置默认程序」页（本应用），用户可在一个界面里
// 把本程序声明的所有类型一次性设为默认。用官方 COM API LaunchAdvancedAssociationUI，
// 失败时回退到 ms-settings 深链。
func OpenDefaultApps() error {
	initialized := comutil.CoInitialize()
	if initialized {
		defer comutil.CoUninitialize()
	}

	ui, ok := comutil.CreateInstance(&clsidAssocUI, &iidAssocUI)
	if !ok || ui == 0 {
		return shellExec("", "ms-settings:defaultapps?registeredAppUser=VLite")
	}
	defer comutil.Call(ui, 2) // Release
	name, err := windows.UTF16PtrFromString(registeredName)
	if err != nil {
		return err
	}
	// IApplicationAssociationRegistrationUI vtable: IUnknown(0-2) + LaunchAdvancedAssociationUI(3)
	hr := comutil.Call(ui, 3, uintptr(unsafe.Pointer(name)))
	if comutil.Failed(hr) {
		return shellExec("", "ms-settings:defaultapps?registeredAppUser=VLite")
	}
	return nil
}

// OpenFileTypeSettings 打开某扩展名的“打开方式”设置页。
func OpenFileTypeSettings(ext string) error {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	return shellExec("", "ms-settings:defaultapps?registeredAppUser=VLite&fileType=."+ext)
}

// UnregisterTool 移除某工具的注册：删掉 ProgID 和相关联的 OpenWithProgids 登记，
// 并把被本工具接管的类型静默还原成备份里的默认程序（没有备份则清掉我们的登记，
// 让系统回落）。调用方负责先从配置里清除备份。
func UnregisterTool(progID string, extensions []string, backups map[string]string) error {
	if progID == "" {
		return errors.New("ProgID 不能为空")
	}
	// 删掉 ProgID 注册树（command / DefaultIcon / 描述）。
	if err := registry.DeleteKey(registry.CURRENT_USER, `Software\Classes\`+progID+`\shell\open\command`); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, `Software\Classes\`+progID+`\DefaultIcon`); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, `Software\Classes\`+progID+`\shell`); err != nil && !errors.Is(err, registry.ErrNotExist) {
		// shell 下可能还有其它动词，忽略不存在即可
		_ = err
	}
	_ = registry.DeleteKey(registry.CURRENT_USER, `Software\Classes\`+progID)

	// 从每个扩展名的 OpenWithProgids / 能力登记里去掉本 ProgID，并还原默认程序。
	for _, ext := range extensions {
		e := strings.ToLower(strings.TrimPrefix(ext, "."))
		if e == "" {
			continue
		}
		dotExt := "." + e
		// 被我们占用的默认程序静默还回去。
		st := QueryAssocStatus([]string{e})[e]
		if IsOurDefault(st, progID) {
			if prev := backups[dotExt]; prev != "" && !strings.EqualFold(prev, progID) {
				_ = setUserChoice(dotExt, prev)
			} else {
				_ = clearUserChoice(dotExt)
				removeOurClassesDefault(e, progID)
			}
		}
		if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Classes\`+dotExt+`\OpenWithProgids`, registry.SET_VALUE); err == nil {
			_ = k.DeleteValue(progID)
			k.Close()
		}
		if k, err := registry.OpenKey(registry.CURRENT_USER, capabilitiesKey+`\FileAssociations`, registry.SET_VALUE); err == nil {
			_ = k.DeleteValue(dotExt)
			k.Close()
		}
	}
	// 用户显式移除后记为不再自动注册，避免下次启动又抢回默认程序。
	markOptedOut()
	notifyAssocChanged()
	return nil
}

// removeOurClassesDefault 只在 Classes\<ext> 默认值确实是 progID 时才删，
// 避免连带清掉别人的登记。
func removeOurClassesDefault(ext, progID string) {
	dotExt := "." + strings.TrimPrefix(strings.ToLower(ext), ".")
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Classes\`+dotExt, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if cur, _, _ := k.GetStringValue(""); strings.EqualFold(cur, progID) {
		_ = k.DeleteValue("")
	}
}

// RestoreDefault 把某扩展名静默还原成接管前的默认程序。
// previous 取自注册时记下的备份（如 "pngfile"）：
//   - 非空：写 UserChoice 为 previous（带合法 Hash），系统立即改回原程序；
//   - 为空：清掉 UserChoice 与我们的 Classes 默认值 / OpenWithProgids 登记，
//     让 Windows 回落到系统默认程序。
//
// 不再返回 needsSettings：还原是静默的；只有系统策略拒绝时才会返回错误。
func RestoreDefault(ext, progID, previous string) error {
	e := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if e == "" {
		return errors.New("扩展名不能为空")
	}
	dotExt := "." + e
	if previous != "" && !strings.EqualFold(previous, progID) {
		if err := setUserChoice(dotExt, previous); err != nil {
			return err
		}
		// Classes 默认值若还是我们的，也一并改回 previous，保持登记一致。
		if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Classes\`+dotExt, registry.QUERY_VALUE|registry.SET_VALUE); err == nil {
			if cur, _, _ := k.GetStringValue(""); strings.EqualFold(cur, progID) {
				_ = k.SetStringValue("", previous)
			}
			k.Close()
		}
		notifyAssocChanged()
		return nil
	}
	// 没有可还原的备份：解除本工具在该扩展名上的全部接管登记。
	if err := clearUserChoice(dotExt); err != nil {
		return err
	}
	removeOurClassesDefault(e, progID)
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Classes\`+dotExt+`\OpenWithProgids`, registry.SET_VALUE); err == nil {
		_ = k.DeleteValue(progID)
		k.Close()
	}
	notifyAssocChanged()
	return nil
}
