; Inno Setup script for the Amax VMS app on Windows. Build with
;   iscc /DAppVersion=0.9.0 /DSource=<Flutter Release folder> /DOutDir=<dir> client.iss

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef NumVersion
  #define NumVersion "0.0.0"
#endif

[Setup]
AppId={{9A4D2C61-7E3B-4F05-8C2A-1B6E5D9F3C27}
AppName=Amax VMS
AppVersion={#AppVersion}
AppPublisher=Amax
AppPublisherURL=https://github.com/Bucifer6/Amax-VMS
VersionInfoVersion={#NumVersion}
DefaultDirName={autopf}\Amax VMS Client
DefaultGroupName=Amax VMS
DisableProgramGroupPage=yes
; Installs for everyone, or just this user without an administrator.
PrivilegesRequired=admin
PrivilegesRequiredOverridesAllowed=dialog
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir={#OutDir}
OutputBaseFilename=amaxvms-client-v{#AppVersion}-windows-x64-setup
SetupIconFile=..\..\client\windows\runner\resources\app_icon.ico
UninstallDisplayIcon={app}\amax_vms.exe
Compression=lzma2
SolidCompression=yes
WizardStyle=modern

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"

[Files]
Source: "{#Source}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\Amax VMS"; Filename: "{app}\amax_vms.exe"
Name: "{autodesktop}\Amax VMS"; Filename: "{app}\amax_vms.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\amax_vms.exe"; Description: "{cm:LaunchProgram,Amax VMS}"; Flags: nowait postinstall skipifsilent
