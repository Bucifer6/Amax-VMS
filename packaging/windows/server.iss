; Inno Setup script for the Amax VMS server on Windows. Build with
;   iscc /DAppVersion=0.9.0 /DSource=<staged server folder> /DOutDir=<dir> server.iss
; It installs the server and MediaMTX in Program Files\Amax VMS, sets up
; and starts the "amaxvms" Windows service, and opens the firewall for
; them. Uninstalling removes the service and program; the data in
; ProgramData\Amax VMS, with recordings, is kept.

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef NumVersion
  #define NumVersion "0.0.0"
#endif

[Setup]
AppId={{5C1B7E0A-3D4F-4B8E-9A61-6F2E8D0C4A11}
AppName=Amax VMS Server
AppVersion={#AppVersion}
AppPublisher=Amax
AppPublisherURL=https://github.com/Bucifer6/Amax-VMS
VersionInfoVersion={#NumVersion}
; The service installer expects this folder, so it can't be changed.
DefaultDirName={autopf}\Amax VMS
DisableDirPage=yes
DefaultGroupName=Amax VMS Server
DisableProgramGroupPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir={#OutDir}
OutputBaseFilename=amaxvms-server-v{#AppVersion}-windows-x64-setup
SetupIconFile=..\..\client\windows\runner\resources\app_icon.ico
UninstallDisplayIcon={app}\amaxvms.exe
InfoAfterFile=server-after-install.txt
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
CloseApplications=no

[Files]
Source: "{#Source}\amaxvms.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Source}\mediamtx.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Source}\MEDIAMTX-LICENSE"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#Source}\YOLOX-LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Source}\onnxruntime.dll"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#Source}\ONNXRUNTIME-LICENSE"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#Source}\ONNXRUNTIME-NOTICES.txt"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#Source}\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\Amax Server Admin Tool"; Filename: "{app}\amaxvms.exe"; Parameters: "admin"; IconFilename: "{app}\amaxvms.exe"
Name: "{group}\Admin token (first sign-in)"; Filename: "{commonappdata}\Amax VMS\admin.token"
Name: "{group}\Data folder"; Filename: "{commonappdata}\Amax VMS"
Name: "{group}\Uninstall Amax VMS Server"; Filename: "{uninstallexe}"

[Run]
; A new install sets up the service; an upgrade starts the one it has.
Filename: "{app}\amaxvms.exe"; Parameters: "install"; StatusMsg: "Setting up the Amax VMS service..."; Flags: runhidden waituntilterminated; Check: not ServiceExists
Filename: "{sys}\sc.exe"; Parameters: "start amaxvms"; Flags: runhidden waituntilterminated; Check: ServiceExists
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""Amax VMS"""; Flags: runhidden waituntilterminated
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall add rule name=""Amax VMS"" dir=in action=allow program=""{app}\amaxvms.exe"" enable=yes"; Flags: runhidden waituntilterminated
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall add rule name=""Amax VMS"" dir=in action=allow program=""{app}\mediamtx.exe"" enable=yes"; Flags: runhidden waituntilterminated

[UninstallRun]
Filename: "{app}\amaxvms.exe"; Parameters: "uninstall"; Flags: runhidden waituntilterminated; RunOnceId: "RemoveService"
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""Amax VMS"""; Flags: runhidden waituntilterminated; RunOnceId: "RemoveFirewall"

[Code]
function ServiceExists: Boolean;
begin
  Result := RegKeyExists(HKLM, 'SYSTEM\CurrentControlSet\Services\amaxvms');
end;

// A running service holds its program files: stop it before replacing them.
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Code: Integer;
begin
  Result := '';
  if ServiceExists then
  begin
    Exec(ExpandConstant('{sys}\sc.exe'), 'stop amaxvms', '', SW_HIDE, ewWaitUntilTerminated, Code);
    Sleep(4000);
  end;
end;
