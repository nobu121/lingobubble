; 语泡 Windows 安装包（NSIS，scripts/release-windows.sh 调用，在 Mac 上用 makensis 构建）
; 装到当前用户目录，不需要管理员权限；开始菜单快捷方式、可选开机启动、卸载入口。
; 由脚本传入：VERSION、SRC（放 exe 和配置说明的目录）、OUT（安装包路径）、ICON、SIGN（签名脚本 %1，%1 是要签的文件）

Unicode true
SetCompressor /SOLID lzma
RequestExecutionLevel user
ManifestDPIAware true ; 高分屏上不发虚

!include MUI2.nsh

Name "语泡 LingoBubble"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\LingoBubble"
BrandingText "语泡 ${VERSION}"

VIProductVersion "${VERSION}.0"
VIAddVersionKey /LANG=0 "ProductName" "语泡 LingoBubble"
VIAddVersionKey /LANG=0 "FileDescription" "语泡 LingoBubble 安装程序"
VIAddVersionKey /LANG=0 "CompanyName" "厦门云磁数字科技有限公司"
VIAddVersionKey /LANG=0 "LegalCopyright" "© 厦门云磁数字科技有限公司"
VIAddVersionKey /LANG=0 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=0 "ProductVersion" "${VERSION}"

; 安装包和卸载程序都签名
!finalize '${SIGN}'
!uninstfinalize '${SIGN}'

!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_ABORTWARNING

!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
; 完成页：运行语泡；第二个勾选框借来做「开机时启动」
!define MUI_FINISHPAGE_RUN "$INSTDIR\LingoBubble.exe"
!define MUI_FINISHPAGE_RUN_TEXT "现在运行语泡"
!define MUI_FINISHPAGE_SHOWREADME ""
!define MUI_FINISHPAGE_SHOWREADME_TEXT "开机时自动启动"
!define MUI_FINISHPAGE_SHOWREADME_FUNCTION SetAutostart
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "SimpChinese"

!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\LingoBubble"
!define RUN_KEY "Software\Microsoft\Windows\CurrentVersion\Run"

Function SetAutostart
  WriteRegStr HKCU "${RUN_KEY}" "LingoBubble" '"$INSTDIR\LingoBubble.exe"'
FunctionEnd

Section "语泡"
  ; 正在运行的旧版本先退出，不然 exe 换不掉
  nsExec::Exec 'taskkill /IM LingoBubble.exe /F'
  Sleep 500
  SetOutPath "$INSTDIR"
  File "${SRC}\LingoBubble.exe"
  File "${SRC}\配置说明.html"
  CreateShortCut "$SMPROGRAMS\语泡.lnk" "$INSTDIR\LingoBubble.exe"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayName" "语泡 LingoBubble"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINST_KEY}" "Publisher" "厦门云磁数字科技有限公司"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\LingoBubble.exe"
  WriteRegStr HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST_KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  nsExec::Exec 'taskkill /IM LingoBubble.exe /F'
  Sleep 500
  Delete "$INSTDIR\LingoBubble.exe"
  Delete "$INSTDIR\配置说明.html"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\语泡.lnk"
  DeleteRegValue HKCU "${RUN_KEY}" "LingoBubble"
  DeleteRegKey HKCU "${UNINST_KEY}"
  ; 配置（%APPDATA%\LingoBubble）留着，重装后接着用
SectionEnd
