; VLite 安装包脚本（Inno Setup 6）
;
; 设计要点：
; - PrivilegesRequired=lowest：应用只写 HKCU，不需要管理员，也不往 Program Files 塞东西。
; - 安装目录在 LocalAppData：单用户应用的标准落点，卸载时整目录可干净移除。
; - 文件关联交给程序自己的 CLI：--install / --uninstall 已经在 registry.rs 里实现，
;   包括接管前的备份还原。安装包只负责在正确时机调用，不重写一遍注册表逻辑。
; - 版本号由 CI 从 Cargo.toml 读出后通过 /DMyAppVersion= 传入，保持唯一来源。
;
; 构建：
;   ISCC.exe /DMyAppVersion=0.1.0 installer\vlite.iss

#ifndef MyAppVersion
  #define MyAppVersion "0.0.0"
#endif

#define MyAppName "VLite"
#define MyAppPublisher "VLite"
#define MyAppExeName "vlite.exe"
#define MyAppId "{{E6AFCCC5-C104-4151-B7FC-2059E140809E}}"

[Setup]
AppId={#MyAppId}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppPublisher={#MyAppPublisher}
DefaultDirName={localappdata}\VLite
DefaultGroupName={#MyAppName}
UninstallDisplayIcon={app}\{#MyAppExeName}
UninstallDisplayName={#MyAppName} {#MyAppVersion}
OutputDir=output
OutputBaseFilename=VLite-{#MyAppVersion}-setup
Compression=lzma2
SolidCompression=yes
PrivilegesRequired=lowest
DisableProgramGroupPage=yes
WizardStyle=modern
ArchitecturesAllowed=x64
ArchitecturesInstallIn64BitMode=x64

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "Create desktop shortcut"; GroupDescription: "Shortcuts:"

[Files]
Source: "..\target\release\{#MyAppExeName}"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; Tasks: desktopicon

; 安装结束才注册关联：此时 exe 已在最终路径，写进注册表的命令行才可靠。
[Run]
Filename: "{app}\{#MyAppExeName}"; Parameters: "--install"; Flags: runhidden

; 卸载时先还原关联再删文件：--uninstall 要读配置里的接管备份，
; 而配置就在 {app} 旁边，必须赶在 Inno 删目录之前跑。
[UninstallRun]
Filename: "{app}\{#MyAppExeName}"; Parameters: "--uninstall"; Flags: runhidden
