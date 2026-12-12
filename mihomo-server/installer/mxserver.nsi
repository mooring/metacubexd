; mxserver Windows installer.
;
; Layout (default install dir %ProgramFiles%\mxserver):
;   %ProgramFiles%\mxserver\mxserver.exe   control server + dashboard host
;   %ProgramFiles%\mxserver\mihomo.exe     kernel (+ wintun.dll for TUN)
;   %ProgramFiles%\mxserver\ui\            MetaCubeXD dashboard
;   %AppData%\mxserver\data\               active config, logs, geo caches
;   %AppData%\mxserver\profiles\           profile store
;   %AppData%\mxserver\mxserver.env        tokens/address, generated once
; State stays per-user in %AppData% regardless of install dir; the
; service registration passes both roots explicitly.
;
; Optional (checkbox, default on): register mxserver as an
; auto-start Windows service. The service runs as LocalSystem (so
; mihomo can create the TUN device) with explicit paths into the
; per-user folder above.
;
; Build: makensis -DPAYLOAD=<payload dir> -DOUTFILE=<setup.exe> mxserver.nsi
; Payload dir must contain mxserver.exe, mihomo.exe, wintun.dll, ui\.

Unicode True
!include "MUI2.nsh"
!include "nsDialogs.nsh"
!include "LogicLib.nsh"

!ifndef PAYLOAD
  !define PAYLOAD "payload"
!endif
!ifndef OUTFILE
  !define OUTFILE "mxserver-setup.exe"
!endif
!ifndef VERSION
  !define VERSION "1.1.0"
!endif

Name "mxserver"
OutFile "${OUTFILE}"
InstallDir "$PROGRAMFILES64\mxserver"
InstallDirRegKey HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\mxserver" "InstallLocation"
RequestExecutionLevel admin
SetCompressor /SOLID lzma
BrandingText "mxserver ${VERSION}"

VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "mxserver"
VIAddVersionKey "FileDescription" "mxserver setup (mihomo control server + MetaCubeXD dashboard)"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" "MetaCubeXD contributors"

Var ServiceCheckbox
Var ServiceChecked
Var ShortcutCheckbox
Var ShortcutChecked

!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_TEXT "Open the mxserver dashboard (http://127.0.0.1:8081)"
!define MUI_FINISHPAGE_RUN_FUNCTION "OpenDashboard"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
Page custom OptionsPageCreate OptionsPageLeave
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

Function .onInit
  StrCpy $ServiceChecked ${BST_CHECKED}
  StrCpy $ShortcutChecked ${BST_CHECKED}
  ; Upgrade of an install that never registered the service: keep
  ; the checkbox off so we do not silently change that choice.
  IfFileExists "$INSTDIR\mxserver.exe" 0 done
  nsExec::ExecToStack 'sc.exe query mxserver'
  Pop $0
  ${If} $0 != 0
    StrCpy $ServiceChecked ${BST_UNCHECKED}
  ${EndIf}
  done:
FunctionEnd

Function OptionsPageCreate
  !insertmacro MUI_HEADER_TEXT "Options" "Choose how mxserver runs on this PC."
  nsDialogs::Create 1018
  Pop $0
  ${NSD_CreateCheckbox} 0 10u 100% 24u "Register mxserver as a Windows service (start automatically at boot)"
  Pop $ServiceCheckbox
  ${NSD_SetState} $ServiceCheckbox $ServiceChecked
  ${NSD_CreateLabel} 12u 36u 95% 36u "The service runs as LocalSystem so mihomo can create the TUN device. It uses the same ui/data/profiles in %AppData%\mxserver. Uncheck to run mxserver.exe manually instead (TUN then needs an elevated prompt)."
  Pop $0
  ${NSD_CreateCheckbox} 0 84u 100% 12u "Create a desktop shortcut to the dashboard"
  Pop $ShortcutCheckbox
  ${NSD_SetState} $ShortcutCheckbox $ShortcutChecked
  nsDialogs::Show
FunctionEnd

Function OptionsPageLeave
  ${NSD_GetState} $ServiceCheckbox $ServiceChecked
  ${NSD_GetState} $ShortcutCheckbox $ShortcutChecked
FunctionEnd

Function OpenDashboard
  ExecShell "open" "http://127.0.0.1:8081"
FunctionEnd

Section "mxserver" SecMain
  SetOutPath "$INSTDIR"

  ; Stop a running instance so the binaries can be replaced.
  IfFileExists "$INSTDIR\mxserver.exe" 0 +2
    nsExec::ExecToLog '"$INSTDIR\mxserver.exe" service stop'
  nsExec::ExecToLog 'taskkill /IM mxserver.exe /F'
  nsExec::ExecToLog 'taskkill /IM mihomo.exe /F'
  Sleep 500

  File "${PAYLOAD}\mxserver.exe"
  File "${PAYLOAD}\mihomo.exe"
  File "${PAYLOAD}\wintun.dll"

  SetOutPath "$INSTDIR\ui"
  File /r "${PAYLOAD}\ui\*.*"

  CreateDirectory "$APPDATA\mxserver\data"
  CreateDirectory "$APPDATA\mxserver\profiles"

  ; Tokens/address, generated once and preserved across upgrades.
  nsExec::ExecToLog '"$INSTDIR\mxserver.exe" init-env "$APPDATA\mxserver\mxserver.env"'

  ; Firewall: allow inbound to the dashboard/API and the proxy ports.
  nsExec::ExecToLog 'netsh advfirewall firewall delete rule name="mxserver"'
  nsExec::ExecToLog 'netsh advfirewall firewall add rule name="mxserver" dir=in action=allow program="$INSTDIR\mxserver.exe" enable=yes'
  nsExec::ExecToLog 'netsh advfirewall firewall delete rule name="mihomo (mxserver)"'
  nsExec::ExecToLog 'netsh advfirewall firewall add rule name="mihomo (mxserver)" dir=in action=allow program="$INSTDIR\mihomo.exe" enable=yes'

  ; Windows service (checkbox).
  ${If} $ServiceChecked == ${BST_CHECKED}
    nsExec::ExecToLog '"$INSTDIR\mxserver.exe" service install'
    nsExec::ExecToLog '"$INSTDIR\mxserver.exe" service start'
  ${EndIf}

  ; Shortcuts.
  CreateDirectory "$SMPROGRAMS\mxserver"
  WriteINIStr "$SMPROGRAMS\mxserver\mxserver dashboard.url" "InternetShortcut" "URL" "http://127.0.0.1:8081"
  CreateShortCut "$SMPROGRAMS\mxserver\Uninstall mxserver.lnk" "$INSTDIR\uninstall.exe"
  ${If} $ShortcutChecked == ${BST_CHECKED}
    WriteINIStr "$DESKTOP\mxserver dashboard.url" "InternetShortcut" "URL" "http://127.0.0.1:8081"
  ${EndIf}

  WriteUninstaller "$INSTDIR\uninstall.exe"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\mxserver" "DisplayName" "mxserver"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\mxserver" "DisplayVersion" "${VERSION}"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\mxserver" "Publisher" "MetaCubeXD"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\mxserver" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\mxserver" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegDWORD HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\mxserver" "NoModify" 1
  WriteRegDWORD HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\mxserver" "NoRepair" 1
SectionEnd

Section "Uninstall"
  nsExec::ExecToLog '"$INSTDIR\mxserver.exe" service stop'
  nsExec::ExecToLog '"$INSTDIR\mxserver.exe" service uninstall'
  nsExec::ExecToLog 'taskkill /IM mxserver.exe /F'
  nsExec::ExecToLog 'taskkill /IM mihomo.exe /F'
  Sleep 500

  nsExec::ExecToLog 'netsh advfirewall firewall delete rule name="mxserver"'
  nsExec::ExecToLog 'netsh advfirewall firewall delete rule name="mihomo (mxserver)"'

  Delete "$SMPROGRAMS\mxserver\mxserver dashboard.url"
  Delete "$SMPROGRAMS\mxserver\Uninstall mxserver.lnk"
  RMDir "$SMPROGRAMS\mxserver"
  Delete "$DESKTOP\mxserver dashboard.url"
  DeleteRegKey HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\mxserver"

  Delete "$INSTDIR\mxserver.exe"
  Delete "$INSTDIR\mihomo.exe"
  Delete "$INSTDIR\wintun.dll"
  Delete "$INSTDIR\uninstall.exe"
  RMDir /r "$INSTDIR\ui"

  MessageBox MB_YESNO|MB_ICONQUESTION "Also delete mxserver data, profiles and tokens in $APPDATA\mxserver?$\n$\nChoose No to keep them for a later reinstall." /SD IDNO IDNO keep
    RMDir /r "$APPDATA\mxserver\data"
    RMDir /r "$APPDATA\mxserver\profiles"
    Delete "$APPDATA\mxserver\mxserver.env"
    RMDir "$APPDATA\mxserver"
  keep:
  RMDir "$INSTDIR"
SectionEnd
