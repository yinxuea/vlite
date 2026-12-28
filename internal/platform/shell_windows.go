//go:build windows

package platform

import (
	"golang.org/x/sys/windows"
)

// shellExec 用 ShellExecuteW 按动词打开文件/目录。动词与路径分别作为参数传入，
// 不拼接命令行，避免命令注入。
func shellExec(verb, path string) error {
	verbPtr, err := windows.UTF16PtrFromString(verb)
	if err != nil {
		return err
	}
	filePtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verbPtr, filePtr, nil, nil, windows.SW_SHOWNORMAL)
}

// OpenFolder 用资源管理器打开目录。
func OpenFolder(dir string) error {
	return shellExec("open", dir)
}

// OpenWithDefault 用系统默认程序打开文件。
func OpenWithDefault(path string) error {
	return shellExec("open", path)
}

// OpenWithDialog 弹出"打开方式"选择器（shell 的 openas 动词）。
func OpenWithDialog(path string) error {
	return shellExec("openas", path)
}

// PrintFile 用系统打印动词打印文件。
func PrintFile(path string) error {
	return shellExec("print", path)
}

// ShowProperties 弹出文件属性对话框。
func ShowProperties(path string) error {
	return shellExec("properties", path)
}
