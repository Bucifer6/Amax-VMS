; Inno Setup script for Amax VMS on Windows: one installer for the server
; and the app, with a page to choose which. Build with
;   iscc /DAppVersion=0.15.0 /DNumVersion=0.15.0 /DServer=<staged server folder>
;        /DClient=<Flutter Release folder> /DOutDir=<dir> amaxvms.iss
; The server goes in Program Files\Amax VMS and runs as the "amaxvms"
; Windows service, as the account NT SERVICE\amaxvms; the app goes in
; Program Files\Amax VMS\App. On first run the app finds the server and
; sets it up (administrator account, recordings disk, cameras).
; Uninstalling keeps the data in ProgramData\Amax VMS, with recordings.

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef NumVersion
  #define NumVersion "0.0.0"
#endif

[Setup]
; The server installer's id, so this one upgrades a server installed by it.
AppId={{5C1B7E0A-3D4F-4B8E-9A61-6F2E8D0C4A11}
AppName=Amax VMS
AppVersion={#AppVersion}
AppPublisher=Amax
AppPublisherURL=https://github.com/Bucifer6/Amax-VMS
VersionInfoVersion={#NumVersion}
; The service expects this folder, so it can't be changed.
DefaultDirName={autopf}\Amax VMS
DisableDirPage=yes
DefaultGroupName=Amax VMS
DisableProgramGroupPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir={#OutDir}
OutputBaseFilename=amaxvms-v{#AppVersion}-windows-x64-setup
SetupIconFile=..\..\client\windows\runner\resources\app_icon.ico
UninstallDisplayIcon={app}\App\amax_vms.exe
UninstallDisplayName=Amax VMS
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
CloseApplications=yes
; Remember the type and parts chosen, so an upgrade offers the same ones.
UsePreviousSetupType=yes

[Types]
Name: "full"; Description: "Server and app (this computer records the cameras)"
Name: "app"; Description: "App only (connect to a server elsewhere)"
Name: "server"; Description: "Server only (set it up from an app on another computer)"
Name: "custom"; Description: "Choose"; Flags: iscustom

[Components]
Name: "server"; Description: "Amax VMS Server: records the cameras, runs as a Windows service"; Types: full server
Name: "server\admintool"; Description: "Amax Server Admin Tool in the Start menu"; Types: full server
Name: "app"; Description: "Amax VMS app: live view, playback, alarms and setup"; Types: full app

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Components: app

[Files]
Source: "{#Server}\amaxvms.exe"; DestDir: "{app}"; Flags: ignoreversion; Components: server
Source: "{#Server}\mediamtx.exe"; DestDir: "{app}"; Flags: ignoreversion; Components: server
Source: "{#Server}\MEDIAMTX-LICENSE"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist; Components: server
Source: "{#Server}\YOLOX-LICENSE"; DestDir: "{app}"; Flags: ignoreversion; Components: server
Source: "{#Server}\onnxruntime.dll"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist; Components: server
Source: "{#Server}\ONNXRUNTIME-LICENSE"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist; Components: server
Source: "{#Server}\ONNXRUNTIME-NOTICES.txt"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist; Components: server
Source: "{#Server}\README.md"; DestDir: "{app}"; Flags: ignoreversion; Components: server
Source: "{#Client}\*"; DestDir: "{app}\App"; Flags: ignoreversion recursesubdirs createallsubdirs; Components: app

[Icons]
Name: "{autoprograms}\Amax VMS"; Filename: "{app}\App\amax_vms.exe"; Components: app
Name: "{autodesktop}\Amax VMS"; Filename: "{app}\App\amax_vms.exe"; Tasks: desktopicon
Name: "{group}\Amax Server Admin Tool"; Filename: "{app}\amaxvms.exe"; Parameters: "admin"; IconFilename: "{app}\amaxvms.exe"; Flags: runminimized; Components: server\admintool
; The server's icon by the clock shows whether it runs, for everyone who signs in.
Name: "{group}\Amax VMS server icon"; Filename: "{app}\amaxvms.exe"; Parameters: "tray"; IconFilename: "{app}\amaxvms.exe"; Flags: runminimized; Components: server\admintool
Name: "{commonstartup}\Amax VMS server icon"; Filename: "{app}\amaxvms.exe"; Parameters: "tray"; IconFilename: "{app}\amaxvms.exe"; Flags: runminimized; Components: server\admintool
Name: "{group}\Server data folder"; Filename: "{commonappdata}\Amax VMS"; Components: server
Name: "{group}\Uninstall Amax VMS"; Filename: "{uninstallexe}"

[Run]
; The service is set up, or on an upgrade updated, in CurStepChanged below.
; Apps and cameras reach the server over TCP; apps find it over UDP.
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""Amax VMS"""; Flags: runhidden waituntilterminated; Components: server
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall add rule name=""Amax VMS"" dir=in action=allow program=""{app}\amaxvms.exe"" enable=yes"; Flags: runhidden waituntilterminated; Components: server
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall add rule name=""Amax VMS"" dir=in action=allow program=""{app}\mediamtx.exe"" enable=yes"; Flags: runhidden waituntilterminated; Components: server
; Then the app opens, finds the server and sets it up. Without the app,
; the Admin Tool shows the setup code for an app on another computer.
Filename: "{app}\amaxvms.exe"; Parameters: "tray"; Flags: nowait runasoriginaluser runminimized; Components: server\admintool
Filename: "{app}\App\amax_vms.exe"; Description: "Open Amax VMS and set up the server"; Flags: nowait postinstall skipifsilent runasoriginaluser; Components: app and server
Filename: "{app}\App\amax_vms.exe"; Description: "{cm:LaunchProgram,Amax VMS}"; Flags: nowait postinstall skipifsilent runasoriginaluser; Components: app and not server
Filename: "{app}\amaxvms.exe"; Parameters: "admin"; Description: "Open the Amax Server Admin Tool (it shows the setup code)"; Flags: nowait postinstall skipifsilent; Components: server and not app

[UninstallRun]
; The tray icon and Admin Tool run in the users' sessions, the service in session 0.
Filename: "{sys}\taskkill.exe"; Parameters: "/F /IM amaxvms.exe /FI ""SESSION ne 0"""; Flags: runhidden waituntilterminated; RunOnceId: "StopTray"
Filename: "{app}\amaxvms.exe"; Parameters: "uninstall"; Flags: runhidden waituntilterminated skipifdoesntexist; RunOnceId: "RemoveService"
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""Amax VMS"""; Flags: runhidden waituntilterminated; RunOnceId: "RemoveFirewall"

[Code]
const
  // The separate app installer of versions before 0.15.
  OldAppKey = 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{9A4D2C61-7E3B-4F05-8C2A-1B6E5D9F3C27}_is1';

function ServiceExists: Boolean;
begin
  Result := RegKeyExists(HKLM, 'SYSTEM\CurrentControlSet\Services\amaxvms');
end;

// Removes the app installed by the old separate app installer, which
// this one replaces, so there is one Amax VMS app.
procedure RemoveOldApp;
var
  Cmd: String;
  Code: Integer;
begin
  if RegQueryStringValue(HKLM, OldAppKey, 'UninstallString', Cmd) or
     RegQueryStringValue(HKCU, OldAppKey, 'UninstallString', Cmd) then
    Exec(RemoveQuotes(Cmd), '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART', '', SW_HIDE, ewWaitUntilTerminated, Code);
end;

// A running service holds its program files: stop it before replacing them.
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Code, I: Integer;
begin
  Result := '';
  // The tray icon and Admin Tool hold the program file too.
  Exec(ExpandConstant('{sys}\taskkill.exe'), '/F /IM amaxvms.exe /FI "SESSION ne 0"', '', SW_HIDE, ewWaitUntilTerminated, Code);
  if WizardIsComponentSelected('server') and ServiceExists then
  begin
    Exec(ExpandConstant('{sys}\sc.exe'), 'stop amaxvms', '', SW_HIDE, ewWaitUntilTerminated, Code);
    // Wait until it has stopped, up to 40 seconds: it can take a while to
    // stop its media server and finish sending alerts.
    for I := 1 to 40 do
    begin
      Sleep(1000);
      if Exec(ExpandConstant('{cmd}'), '/C sc query amaxvms | find "STOPPED"', '', SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0) then
        Break;
    end;
    Sleep(500);
  end;
  if WizardIsComponentSelected('app') then
    RemoveOldApp;
end;

// Sets the service up. On an upgrade, "install" keeps the service's
// settings (data and recordings folders, address, retention) and moves a
// service that ran as LocalSystem, as earlier releases' did, to its own
// account NT SERVICE\amaxvms; when the account can't be given its
// folders, the service stays on LocalSystem. Should install fail, the
// service is started as it was: "service start" waits for a service
// still stopping.
procedure SetUpService;
var
  Code: Integer;
begin
  WizardForm.StatusLabel.Caption := 'Setting up the Amax VMS service...';
  if (not Exec(ExpandConstant('{app}\amaxvms.exe'), 'install', '', SW_HIDE, ewWaitUntilTerminated, Code) or (Code <> 0)) and
     ServiceExists then
  begin
    Log(Format('amaxvms install failed (%d); starting the service as it was', [Code]));
    WizardForm.StatusLabel.Caption := 'Starting the Amax VMS service...';
    Exec(ExpandConstant('{app}\amaxvms.exe'), 'service start', '', SW_HIDE, ewWaitUntilTerminated, Code);
  end;
end;

// Taking the server off a computer that has it removes the service; its
// data and recordings stay.
procedure CurStepChanged(CurStep: TSetupStep);
var
  Code: Integer;
begin
  if CurStep <> ssPostInstall then
    Exit;
  if WizardIsComponentSelected('server') then
    SetUpService
  else if ServiceExists and FileExists(ExpandConstant('{app}\amaxvms.exe')) then
    Exec(ExpandConstant('{app}\amaxvms.exe'), 'uninstall', '', SW_HIDE, ewWaitUntilTerminated, Code);
end;
