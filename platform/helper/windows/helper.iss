#if DecodeVer(Ver) != "7.1.1"
  #error Use the pinned Inno Setup 7.1.1 compiler.
#endif

[Setup]
AppId=com.shiftbox.local-helper
AppName=ShiftBox Local Helper
AppVersion={#HelperVersion}
AppPublisher=ShiftBox
DefaultDirName={localappdata}\Programs\ShiftBox Local Helper
DisableDirPage=yes
UsePreviousAppDir=no
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
#ifdef SignHelper
SignTool=shiftbox
SignedUninstaller=yes
#endif
MinVersion=10.0.22000
; Inno's x64 setup host can run on Windows ARM64. Gate the native Go payload
; on the actual OS architecture before Setup installs anything.
SetupArchitecture=x64
#if TargetArch == "x64"
ArchitecturesAllowed=x64os
#elif TargetArch == "arm64"
ArchitecturesAllowed=arm64
#else
  #error Unsupported Windows helper architecture.
#endif
ArchitecturesInstallIn64BitMode=win64
OutputBaseFilename=ShiftBox-Local-Helper-windows-{#TargetArch}
SetupIconFile=..\..\..\branding\icons\favicon.ico
UninstallDisplayName=ShiftBox Local Helper
VersionInfoVersion={#HelperVersion}
CloseApplications=no
RestartApplications=no

[Files]
Source: "{#Payload}"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#HelperConfig}"; DestDir: "{app}"; DestName: "shiftbox-helper.json"; Flags: ignoreversion
Source: "..\..\..\branding\icons\favicon.ico"; DestDir: "{app}"; DestName: "shiftbox-helper.ico"; Flags: ignoreversion

[Icons]
Name: "{userprograms}\ShiftBox Local Helper"; Filename: "{app}\shiftbox-helper.exe"; IconFilename: "{app}\shiftbox-helper.ico"

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "ShiftBox Local Helper"; ValueData: """{app}\shiftbox-helper.exe"" run"; Flags: uninsdeletevalue

[Code]
{ SetupArchitecture=x64 for both packages. Pascal Script packs records, so
  retain the two alignment gaps in the Win64 STARTUPINFOW layout. }
type
  TStartupInfo64 = record
    Size, AlignPointers: Cardinal;
    Reserved, Desktop, Title: NativeUInt;
    X, Y, XSize, YSize, XChars, YChars, FillAttribute, Flags: Cardinal;
    ShowWindow, ReservedSize: Word;
    AlignHandles: Cardinal;
    ReservedBytes, StdInput, StdOutput, StdError: NativeUInt;
  end;
  TChildProcess = record
    ProcessHandle, ThreadHandle: THandle;
    ProcessId, ThreadId: Cardinal;
  end;

function SaferCreateLevel(Scope, Level, Flags: Cardinal; var Handle: THandle; Reserved: NativeUInt): BOOL;
  external 'SaferCreateLevel@advapi32.dll stdcall';
function SaferComputeTokenFromLevel(Level, Input: THandle; var Token: THandle; Flags: Cardinal; Reserved: NativeUInt): BOOL;
  external 'SaferComputeTokenFromLevel@advapi32.dll stdcall';
function SaferCloseLevel(Level: THandle): BOOL;
  external 'SaferCloseLevel@advapi32.dll stdcall';
function CreateProcessAsUser(Token: THandle; AppName, CommandLine: String;
  ProcessAttributes, ThreadAttributes: NativeUInt; Inherit: BOOL; Flags: Cardinal;
  Environment: NativeUInt; Directory: String; var Startup: TStartupInfo64; var Child: TChildProcess): BOOL;
  external 'CreateProcessAsUserW@advapi32.dll stdcall';
function WaitForSingleObject(Handle: THandle; Milliseconds: Cardinal): Cardinal;
  external 'WaitForSingleObject@kernel32.dll stdcall';
function GetExitCodeProcess(Process: THandle; var ExitCode: Integer): BOOL;
  external 'GetExitCodeProcess@kernel32.dll stdcall';
function CloseHandle(Handle: THandle): BOOL;
  external 'CloseHandle@kernel32.dll stdcall';
function OpenEvent(Access: Cardinal; Inherit: BOOL; Name: String): THandle;
  external 'OpenEventW@kernel32.dll stdcall';
function SetEvent(Handle: THandle): BOOL;
  external 'SetEvent@kernel32.dll stdcall';

var
  UninstallGuardSet: Boolean;

{ Run only this installation's helper as the same user in the same session.
  SAFER_LEVELID_NORMALUSER also works when the desktop has no linked UAC token. }
procedure RunInstalledHelper(const Command: String; WaitForExit: Boolean);
var
  Helper, Directory, Line: String;
  Level, Token: THandle;
  Startup: TStartupInfo64;
  Child: TChildProcess;
  ExitCode: Integer;
  Output: TExecOutput;
begin
  Directory := ExpandConstant('{app}');
  Helper := Directory + '\shiftbox-helper.exe';
  if IsAdmin then begin
    if not SaferCreateLevel(1, $20000, 1, Level, 0) then RaiseException(SysErrorMessage(DLLGetLastError));
    try
      if not SaferComputeTokenFromLevel(Level, 0, Token, 0, 0) then RaiseException(SysErrorMessage(DLLGetLastError));
    finally
      SaferCloseLevel(Level);
    end;
    try
      Startup.Size := SizeOf(Startup);
      Line := '"' + Helper + '" ' + Command;
      if not CreateProcessAsUser(Token, Helper, Line, 0, 0, False, 0, 0, Directory, Startup, Child) then
        RaiseException(SysErrorMessage(DLLGetLastError));
    finally
      CloseHandle(Token);
    end;
    CloseHandle(Child.ThreadHandle);
    try
      if not WaitForExit then Exit;
      if WaitForSingleObject(Child.ProcessHandle, 30000) <> 0 then
        RaiseException('Timed out waiting for ShiftBox Local Helper.');
      if not GetExitCodeProcess(Child.ProcessHandle, ExitCode) then RaiseException(SysErrorMessage(DLLGetLastError));
    finally
      CloseHandle(Child.ProcessHandle);
    end;
  end else if WaitForExit then begin
    if not ExecAndCaptureOutput(Helper, Command, Directory, SW_HIDE, ewWaitUntilTerminated, ExitCode, Output) then
      RaiseException(SysErrorMessage(ExitCode));
    if (ExitCode <> 0) and (GetArrayLength(Output.StdErr) > 0) then RaiseException(Output.StdErr[0]);
  end else begin
    if not Exec(Helper, Command, Directory, SW_SHOWNORMAL, ewNoWait, ExitCode) then
      RaiseException(SysErrorMessage(ExitCode));
    Exit;
  end;
  if ExitCode <> 0 then RaiseException(Format('ShiftBox Local Helper exited with code %d.', [ExitCode]));
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then RunInstalledHelper('run', False);
end;

{ Older installs can have an administrator-owned runner. Signal its existing
  per-user, per-executable event directly without running the old binary elevated.
  The event name must match runnerEventName in native_windows.go. }
procedure StopInstalledRunner(const Helper: String);
var
  Output: TExecOutput;
  ExitCode, Separator: Integer;
  Identity, Sid, Scope: String;
  Event: THandle;
  Error: Cardinal;
begin
  if not ExecAndCaptureOutput(ExpandConstant('{sys}\whoami.exe'), '/user /fo csv /nh',
      ExpandConstant('{sys}'), SW_HIDE, ewWaitUntilTerminated, ExitCode, Output) then
    RaiseException(SysErrorMessage(ExitCode));
  if (ExitCode <> 0) or (GetArrayLength(Output.StdOut) <> 1) then
    RaiseException('Windows could not identify the installing account.');
  Identity := Trim(Output.StdOut[0]);
  Separator := Pos('","S-1-', Identity);
  if (Separator = 0) or (Copy(Identity, Length(Identity), 1) <> '"') then
    RaiseException('Windows returned an unknown account identifier.');
  Sid := Copy(Identity, Separator + 3, Length(Identity) - Separator - 3);
  Scope := Lowercase(GetSHA256OfString(Utf8Encode(Sid + #0 + Lowercase(Helper))));
  Event := OpenEvent(2, False, 'Global\ShiftBox.LocalHelper.' + Scope + '.stop');
  if Event = 0 then begin
    Error := DLLGetLastError;
    if Error <> 2 then RaiseException(SysErrorMessage(Error));
    Exit;
  end;
  try
    if not SetEvent(Event) then RaiseException(SysErrorMessage(DLLGetLastError));
  finally
    CloseHandle(Event);
  end;
end;

function RunMaintenance(const Command: String): Boolean;
var
  Helper, Detail: String;
  Stream: TFileStream;
  Attempt: Integer;
begin
  Helper := ExpandConstant('{app}\shiftbox-helper.exe');
  repeat
    Result := False;
    try
      if IsAdmin then StopInstalledRunner(Helper)
      else RunInstalledHelper(Command, True);
      { The runner signals completion just before Windows releases its image. }
      for Attempt := 1 to 100 do begin
        try
          Stream := TFileStream.Create(Helper, fmOpenReadWrite or fmShareExclusive);
          Stream.Free;
          Break;
        except
          if Attempt = 100 then RaiseException(GetExceptionMessage);
        end;
        Sleep(100);
      end;
      if IsAdmin then RunInstalledHelper(Command, True);
      Result := True;
      Exit;
    except
      Detail := GetExceptionMessage;
    end;
  until SuppressibleMsgBox(Detail + #13#10#13#10 +
    'Close active ShiftBox SSH or editor connections, then retry.',
    mbError, MB_RETRYCANCEL, IDCANCEL) <> IDRETRY;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  if CompareText(ExpandConstant('{app}'), ExpandConstant('{localappdata}\Programs\ShiftBox Local Helper')) <> 0 then begin
    Result := 'Install ShiftBox Local Helper in its standard per-user directory.';
    Exit;
  end;
  if FileExists(ExpandConstant('{app}\shiftbox-helper.exe')) then
    if not RunMaintenance('maintenance stop') then begin
      Result := 'The installed helper could not be replaced. Resolve the reported problem and run this installer again.';
      Exit;
    end;
  { Repair an interrupted offline uninstall before resuming the runner. }
  if FileExists(ExpandConstant('{app}\uninstalling')) then
    if not DeleteFile(ExpandConstant('{app}\uninstalling')) then
      Result := 'The previous uninstall is still busy. Close it and retry the update.';
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  { usUninstall runs after confirmation and before Inno processes its log.
    An exception here aborts removal while the installed helper can retry. }
  if CurUninstallStep = usUninstall then begin
    UninstallGuardSet := SaveStringToFile(ExpandConstant('{app}\uninstalling'), '', False);
    if not UninstallGuardSet then
      RaiseException('Could not reserve the installed helper for removal. Close other installers and retry.');
    if not RunMaintenance('maintenance uninstall') then
      Abort;
  end;
end;

procedure DeinitializeUninstall;
begin
  if UninstallGuardSet then begin
    DeleteFile(ExpandConstant('{app}\uninstalling'));
    { A successful uninstall left only the guard. This removes an empty
      directory and preserves any unrelated files the user placed there. }
    RemoveDir(ExpandConstant('{app}'));
  end;
end;
