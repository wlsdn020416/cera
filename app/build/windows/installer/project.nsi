Unicode true

####
## Please note: Template replacements don't work in this file. They are provided with default defines like
## mentioned underneath.
## If the keyword is not defined, "wails_tools.nsh" will populate them with the values from ProjectInfo.
## If they are defined here, "wails_tools.nsh" will not touch them. This allows to use this project.nsi manually
## from outside of Wails for debugging and development of the installer.
##
## For development first make a wails nsis build to populate the "wails_tools.nsh":
## > wails build --target windows/amd64 --nsis
## Then you can call makensis on this file with specifying the path to your binary:
## For a AMD64 only installer:
## > makensis -DARG_WAILS_AMD64_BINARY=..\..\bin\app.exe
## For a ARM64 only installer:
## > makensis -DARG_WAILS_ARM64_BINARY=..\..\bin\app.exe
## For a installer with both architectures:
## > makensis -DARG_WAILS_AMD64_BINARY=..\..\bin\app-amd64.exe -DARG_WAILS_ARM64_BINARY=..\..\bin\app-arm64.exe
####
## The following information is taken from the ProjectInfo file, but they can be overwritten here.
####
## !define INFO_PROJECTNAME    "MyProject" # Default "{{.Name}}"
## !define INFO_COMPANYNAME    "MyCompany" # Default "{{.Info.CompanyName}}"
## !define INFO_PRODUCTNAME    "MyProduct" # Default "{{.Info.ProductName}}"
## !define INFO_PRODUCTVERSION "1.0.0"     # Default "{{.Info.ProductVersion}}"
## !define INFO_COPYRIGHT      "Copyright" # Default "{{.Info.Copyright}}"
###
## !define PRODUCT_EXECUTABLE  "Application.exe"      # Default "${INFO_PROJECTNAME}.exe"
## !define UNINST_KEY_NAME     "UninstKeyInRegistry"  # Default "${INFO_COMPANYNAME}${INFO_PRODUCTNAME}"
####
## !define REQUEST_EXECUTION_LEVEL "admin"            # Default "admin"  see also https://nsis.sourceforge.io/Docs/Chapter4.html
####
## The default app name would be Cera.exe, which is the same file as the bundled CLI (cera.exe) on Windows.
!define PRODUCT_EXECUTABLE "cera-app.exe"
!define CERA_CLI "cera.exe"
## Install for the current user only: no administrator prompt, and the installer can always reach the
## user's own daemon to stop it. scripts/build-windows.ps1 passes the same values through wails.
!ifndef WAILS_INSTALL_SCOPE
  !define WAILS_INSTALL_SCOPE "user"
!endif
!ifndef REQUEST_EXECUTION_LEVEL
  !define REQUEST_EXECUTION_LEVEL "user"
!endif
####
## Include the wails tools
####
!include "wails_tools.nsh"

# The version information for this two must consist of 4 parts
VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIFileVersion    "${INFO_PRODUCTVERSION}.0"

VIAddVersionKey "CompanyName"     "${INFO_COMPANYNAME}"
VIAddVersionKey "FileDescription" "${INFO_PRODUCTNAME} Installer"
VIAddVersionKey "ProductVersion"  "${INFO_PRODUCTVERSION}"
VIAddVersionKey "FileVersion"     "${INFO_PRODUCTVERSION}"
VIAddVersionKey "LegalCopyright"  "${INFO_COPYRIGHT}"
VIAddVersionKey "ProductName"     "${INFO_PRODUCTNAME}"

# Enable HiDPI support. https://nsis.sourceforge.io/Reference/ManifestDPIAware
ManifestDPIAware true

!include "MUI.nsh"

!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
# !define MUI_WELCOMEFINISHPAGE_BITMAP "resources\leftimage.bmp" #Include this to add a bitmap on the left side of the Welcome Page. Must be a size of 164x314
!define MUI_FINISHPAGE_NOAUTOCLOSE # Wait on the INSTFILES page so the user can take a look into the details of the installation steps
!define MUI_ABORTWARNING # This will warn the user if they exit from the installer.

!insertmacro MUI_PAGE_WELCOME # Welcome to the installer page.
# !insertmacro MUI_PAGE_LICENSE "resources\eula.txt" # Adds a EULA page to the installer
!insertmacro MUI_PAGE_DIRECTORY # In which folder install page.
!insertmacro MUI_PAGE_INSTFILES # Installing page.
!insertmacro MUI_PAGE_FINISH # Finished installation page.

!insertmacro MUI_UNPAGE_INSTFILES # Uinstalling page

!insertmacro MUI_LANGUAGE "English" # Set the Language of the installer

## The following two statements can be used to sign the installer and the uninstaller. The path to the binaries are provided in %1
#!uninstfinalize 'signtool --file "%1"'
#!finalize 'signtool --file "%1"'

Name "${INFO_PRODUCTNAME}"
OutFile "..\..\bin\${INFO_PROJECTNAME}-${ARCH}-installer.exe" # Name of the installer's file.
!ifdef WAILS_INSTALL_SCOPE
  !if "${WAILS_INSTALL_SCOPE}" == "user"
    InstallDir "$LOCALAPPDATA\Programs\${INFO_PRODUCTNAME}"
  !else
    InstallDir "$PROGRAMFILES64\${INFO_COMPANYNAME}\${INFO_PRODUCTNAME}"
  !endif
!else
  InstallDir "$PROGRAMFILES64\${INFO_COMPANYNAME}\${INFO_PRODUCTNAME}"
!endif # Default installing folder ($PROGRAMFILES is Program Files folder).
!if "${WAILS_INSTALL_SCOPE}" == "user"
  InstallDirRegKey HKCU "${UNINST_KEY}" "InstallLocation" # Reinstall over the previous folder.
!endif
ShowInstDetails show # This will always show the installation details.

Function .onInit
   !insertmacro wails.checkArchitecture
FunctionEnd

## Windows locks running executables. Before replacing or deleting them, ask the user to close the app
## (it would start the daemon again), then stop the daemon and wait until cera.exe is released.
## Agents keep running in hc; the daemon picks them up again when Cera starts.
!macro CERA_RELEASE_FILES UN
Function ${UN}ceraReleaseFiles
    Push $R0
    Push $R1

  checkApp:
    IfFileExists "$INSTDIR\${PRODUCT_EXECUTABLE}" 0 stopDaemon
    ClearErrors
    FileOpen $R0 "$INSTDIR\${PRODUCT_EXECUTABLE}" a # Fails while the app is running. Does not change the file.
    IfErrors appRunning
    FileClose $R0
    Goto stopDaemon
  appRunning:
    MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "Cera is running. Close the Cera window and click Retry." /SD IDCANCEL IDRETRY checkApp
    Goto locked

  stopDaemon:
    IfFileExists "$INSTDIR\${CERA_CLI}" 0 released
    DetailPrint "Stopping the Cera daemon"
    nsExec::Exec /TIMEOUT=15000 '"$INSTDIR\${CERA_CLI}" daemon stop'
    Pop $R0
    StrCpy $R1 0
  waitDaemon: # The daemon closes its connection shortly before the process ends.
    ClearErrors
    FileOpen $R0 "$INSTDIR\${CERA_CLI}" a
    IfErrors daemonRunning
    FileClose $R0
    Goto released
  daemonRunning:
    Sleep 500
    IntOp $R1 $R1 + 1
    IntCmp $R1 20 0 waitDaemon 0
    MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$INSTDIR\${CERA_CLI} is still in use. Close programs that use it and click Retry." /SD IDCANCEL IDRETRY stopDaemon

  locked:
    SetErrorLevel 2
    Abort "Cera is still running. Nothing was changed."

  released:
    ClearErrors
    Pop $R1
    Pop $R0
FunctionEnd
!macroend
!insertmacro CERA_RELEASE_FILES ""
!insertmacro CERA_RELEASE_FILES "un."

Section
    !insertmacro wails.setShellContext

    Call ceraReleaseFiles

    # Downloads and installs WebView2 when it is missing. If that fails (offline), the app offers it again at startup.
    !insertmacro wails.webview2runtime

    SetOutPath $INSTDIR

    !insertmacro wails.files
    File "/oname=${CERA_CLI}" "..\..\bin\cli\cera.exe" # Built by scripts/build-windows.ps1

    CreateShortcut "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
    CreateShortCut "$DESKTOP\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"

    !insertmacro wails.associateFiles
    !insertmacro wails.associateCustomProtocols

    !insertmacro wails.writeUninstaller
    !if "${WAILS_INSTALL_SCOPE}" == "user"
        WriteRegStr HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
    !endif
SectionEnd

Section "uninstall"
    !insertmacro wails.setShellContext

    Call un.ceraReleaseFiles

    RMDir /r "$AppData\${PRODUCT_EXECUTABLE}" # Remove the WebView2 DataPath. Settings in $AppData\cera are kept.

    # Delete only what was installed: the user may have chosen a folder that holds other files.
    Delete "$INSTDIR\${PRODUCT_EXECUTABLE}"
    Delete "$INSTDIR\${CERA_CLI}"

    Delete "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk"
    Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"

    !insertmacro wails.unassociateFiles
    !insertmacro wails.unassociateCustomProtocols

    !insertmacro wails.deleteUninstaller

    SetOutPath $TEMP # A folder in use as the working directory cannot be removed.
    RMDir "$INSTDIR"
SectionEnd
