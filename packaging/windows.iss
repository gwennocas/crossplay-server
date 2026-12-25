; Build: iscc /DAppVersion=1.0.0 packaging\windows.iss
#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif

[Setup]
; Never change AppId: it is how a new version finds and replaces the old one.
AppId={{6B0E4C3E-7C0B-4B7C-9B53-2E3E2B1B6A41}
AppName=Crossplay Server
AppVersion={#AppVersion}
AppPublisher=gwennocas
AppPublisherURL=https://github.com/gwennocas/crossplay-server
LicenseFile=..\LICENSE
SetupIconFile=icon.ico
UninstallDisplayIcon={app}\CrossplayServer.exe
; Per user: no administrator password. Worlds live in the home folder and survive an uninstall.
PrivilegesRequired=lowest
DefaultDirName={autopf}\Crossplay Server
DisableProgramGroupPage=yes
MinVersion=10.0
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
WizardStyle=modern
OutputDir=..\bin
OutputBaseFilename=CrossplayServer-Setup

[Tasks]
Name: desktopicon; Description: "{cm:CreateDesktopIcon}"

[Files]
Source: "..\bin\CrossplayServer.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\LICENSE"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\Crossplay Server"; Filename: "{app}\CrossplayServer.exe"
Name: "{autodesktop}\Crossplay Server"; Filename: "{app}\CrossplayServer.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\CrossplayServer.exe"; Description: "{cm:LaunchProgram,Crossplay Server}"; Flags: nowait postinstall skipifsilent
Filename: "{app}\CrossplayServer.exe"; Flags: nowait; Check: IsAppUpdate

[Code]
// The app updates itself with /RELAUNCH=1 and closes. Its window holds this mutex until it is gone.
function IsAppUpdate: Boolean;
begin
  Result := ExpandConstant('{param:RELAUNCH|0}') = '1';
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Tries: Integer;
begin
  Result := '';
  if IsAppUpdate then
    for Tries := 1 to 150 do
      if CheckForMutexes('wails-app-crossplay-server-25565sim') then Sleep(200);
end;
