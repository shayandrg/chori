#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif

[Setup]
AppId={{6E0D5C3B-4B0E-4C57-9D0B-2C1C7E1A9F42}
AppName=chori
AppVersion={#AppVersion}
VersionInfoVersion={#AppVersion}
AppPublisher=chori
DefaultDirName={autopf}\chori
; The app itself needs admin, so ask once here instead of again at launch.
PrivilegesRequired=admin
UsedUserAreasWarning=no
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
DisableDirPage=no
DisableProgramGroupPage=yes
DisableReadyPage=yes
CloseApplications=force
RestartApplications=no
SetupIconFile=..\app\windows\runner\resources\app_icon.ico
UninstallDisplayIcon={app}\chori.exe
WizardStyle=modern
Compression=lzma2/max
SolidCompression=yes
OutputDir=..\dist
OutputBaseFilename=chori-windows-{#AppVersion}
#ifdef Sign
SignTool=sign
SignedUninstaller=yes
#endif

[Messages]
ConfirmUninstall=Remove %1 from this PC?%n%nThis also deletes your settings, saved servers, logs and activation code. You need the code again if you reinstall.

[Files]
Source: "..\app\build\windows\x64\runner\Release\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs
Source: "..\core\wintun\wintun.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\core\wintun\LICENSE.txt"; DestDir: "{app}"; DestName: "wintun-LICENSE.txt"; Flags: ignoreversion

[InstallDelete]
; The installer of the driver that older versions used. The driver itself stays,
; because other programs may use it.
Type: filesandordirs; Name: "{app}\driver"

[Icons]
Name: "{userprograms}\chori"; Filename: "{app}\chori.exe"
Name: "{userdesktop}\chori"; Filename: "{app}\chori.exe"; Check: not WizardSilent

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: none; ValueName: "ChoriConnect"; Flags: uninsdeletevalue

[UninstallDelete]
Type: files; Name: "{userdesktop}\chori.lnk"

[Run]
Filename: "{app}\chori.exe"; Flags: nowait shellexec

[UninstallRun]
Filename: "{sys}\schtasks.exe"; Parameters: "/Delete /TN ChoriConnectStartup /F"; Flags: runhidden; RunOnceId: "startup"
Filename: "{sys}\taskkill.exe"; Parameters: "/F /IM chori.exe /IM chori-core.exe"; Flags: runhidden; RunOnceId: "stop"
Filename: "{app}\chori-core.exe"; Parameters: "--unblock"; Flags: runhidden; RunOnceId: "unblock"

[Code]
const
  UninstallKey = 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{6E0D5C3B-4B0E-4C57-9D0B-2C1C7E1A9F42}_is1';

var
  Installed: Boolean;

{ Versions up to 1.0.2 were registered per user. }
function Registered(const Name: String): String;
begin
  Result := '';
  if not RegQueryStringValue(HKCU, UninstallKey, Name, Result) then
    RegQueryStringValue(HKLM, UninstallKey, Name, Result);
  Result := RemoveQuotes(Result);
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  I, Code: Integer;
  OldDir, OldUninstaller, Schtasks: String;
  RunsAtStartup: Boolean;
begin
  Result := '';
  if WizardSilent then
    for I := 1 to 150 do
    begin
      if not CheckForMutexes('Local\ChoriConnectSingleInstanceMutex') then
        break;
      Sleep(200);
    end;

  { Installing to another folder moves the app instead of leaving two copies. }
  OldDir := RemoveBackslash(Registered('InstallLocation'));
  OldUninstaller := Registered('UninstallString');
  if (OldDir <> '') and (CompareText(OldDir, RemoveBackslash(WizardDirValue)) <> 0) and FileExists(OldUninstaller) then
  begin
    { The old uninstaller deletes the startup task. The app corrects the battery settings of this one when it opens. }
    Schtasks := ExpandConstant('{sys}\schtasks.exe');
    RunsAtStartup := Exec(Schtasks, '/Query /TN ChoriConnectStartup', '', SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0);
    Exec(OldUninstaller, '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART', '', SW_HIDE, ewWaitUntilTerminated, Code);
    if RunsAtStartup then
      Exec(Schtasks, '/Create /TN ChoriConnectStartup /TR "\"' + AddBackslash(WizardDirValue) + 'chori.exe\" --startup" /SC ONLOGON /RL HIGHEST /F', '', SW_HIDE, ewWaitUntilTerminated, Code);
  end;
end;

procedure RemovePerUserEntry;
var
  OldExe, NewExe: String;
begin
  if not RegQueryStringValue(HKCU, UninstallKey, 'UninstallString', OldExe) then
    exit;
  OldExe := RemoveQuotes(OldExe);
  RegQueryStringValue(HKLM, UninstallKey, 'UninstallString', NewExe);
  if (NewExe <> '') and (CompareText(OldExe, RemoveQuotes(NewExe)) <> 0) then
  begin
    DeleteFile(OldExe);
    DeleteFile(ChangeFileExt(OldExe, '.dat'));
    DeleteFile(ChangeFileExt(OldExe, '.msg'));
  end;
  RegDeleteKeyIncludingSubkeys(HKCU, UninstallKey);
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
    RemovePerUserEntry;
  if CurStep = ssDone then
    Installed := True;
end;

{ Reopen the old version when a silent update fails. }
procedure DeinitializeSetup;
var
  Code: Integer;
  Exe: String;
begin
  Exe := ExpandConstant('{param:DIR|}') + '\chori.exe';
  if not Installed and WizardSilent and FileExists(Exe) then
    ShellExec('', Exe, '', '', SW_SHOWNORMAL, ewNoWait, Code);
end;

{ Moving the app to another folder also uninstalls, silently, and must keep the
  data. /CLEAN is for tests. }
function RemovesData: Boolean;
begin
  Result := not UninstallSilent or (Pos('/CLEAN', Uppercase(GetCmdTail)) > 0);
end;

procedure DeleteFolder(const Path: String);
var
  I: Integer;
begin
  { A helper that was just stopped can hold its files for a moment. }
  for I := 1 to 20 do
  begin
    if not DirExists(Path) or DelTree(Path, True, True, True) then
      exit;
    Sleep(250);
  end;
end;

procedure ForgetTrayIcon;
var
  Keys: TArrayOfString;
  I: Integer;
  Exe, Path: String;
begin
  Exe := ExpandConstant('{app}\chori.exe');
  if not RegGetSubkeyNames(HKCU, 'Control Panel\NotifyIconSettings', Keys) then
    exit;
  for I := 0 to GetArrayLength(Keys) - 1 do
    if RegQueryStringValue(HKCU, 'Control Panel\NotifyIconSettings\' + Keys[I], 'ExecutablePath', Path) then
    begin
      // Known folders are stored as "{GUID}\chori\chori.exe".
      if Pos('}', Path) > 0 then
        Delete(Path, 1, Pos('}', Path));
      if (Path <> '') and (CompareText(Copy(Exe, Length(Exe) - Length(Path) + 1, Length(Path)), Path) = 0) then
        RegDeleteKeyIncludingSubkeys(HKCU, 'Control Panel\NotifyIconSettings\' + Keys[I]);
    end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Code: Integer;
begin
  if not RemovesData then
    exit;
  if CurUninstallStep = usUninstall then
  begin
    Exec(ExpandConstant('{sys}\taskkill.exe'), '/F /T /IM chori.exe /IM chori-core.exe', '', SW_HIDE, ewWaitUntilTerminated, Code);
    Exec(ExpandConstant('{app}\chori-core.exe'), '--clean', '', SW_HIDE, ewWaitUntilTerminated, Code);
    ForgetTrayIcon;
  end;
  if CurUninstallStep = usPostUninstall then
  begin
    DeleteFolder(ExpandConstant('{userappdata}\ChoriConnect'));
    DeleteFolder(ExpandConstant('{userappdata}\Chori'));
    DeleteFolder(ExpandConstant('{localappdata}\chori'));
    RegDeleteKeyIncludingSubkeys(HKCU, 'Software\ChoriConnect');
    RegDeleteValue(HKCU, 'Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run', 'ChoriConnect');
  end;
end;
