[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^\d+\.\d+\.\d+(\.\d+)?$')][string]$Version,
    [Parameter(Mandatory)][ValidateSet('x64', 'arm64')][string]$Architecture,
    [Parameter(Mandatory)][string]$OutputDirectory,
    [Parameter(Mandatory)][ValidatePattern('^[0-9a-f]{40}$')][string]$SourceRevision,
    [string]$InnoInstaller,
    [string]$ControllerOrigin,
    [switch]$Unsigned
)
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/signing.ps1"
$repo = (Resolve-Path "$PSScriptRoot/../../..").Path
$output = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputDirectory)
$filename = "ShiftBox-Local-Helper-windows-$Architecture.exe"
$destination = Join-Path $output $filename
if (Test-Path -LiteralPath $destination) { throw "Installer already exists at $destination" }

# Pin the entire compiler distribution, including its loader and uninstall templates.
# Source: https://files.jrsoftware.org/is/7/innosetup-7.1.1-x64.exe.issig
$innoHash = '8a5a6711c3766a6e5fb74f280ba0e3551e719ce94538d901fdbd1f8f9920b3f0'
$stage = Join-Path ([IO.Path]::GetTempPath()) ('shiftbox-build-' + [guid]::NewGuid())
$null = New-Item -Type Directory -Path $stage
$oldOS, $oldArch, $oldCgo = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
try {
    & "$PSScriptRoot/controller-config.ps1" -Destination (Join-Path $stage 'shiftbox-helper.json') -ControllerOrigin $ControllerOrigin
    if (!$InnoInstaller) {
        $InnoInstaller = Join-Path $stage 'innosetup-7.1.1-x64.exe'
        Invoke-WebRequest -UseBasicParsing -OutFile $InnoInstaller -Uri 'https://github.com/jrsoftware/issrc/releases/download/is-7_1_1/innosetup-7.1.1-x64.exe'
    }
    if ((Get-FileHash -LiteralPath $InnoInstaller -Algorithm SHA256).Hash -ne $innoHash) {
        throw 'Inno Setup 7.1.1 SHA-256 mismatch.'
    }
    if (!$Unsigned) {
        Assert-SigningInputs $env:SHIFTBOX_WINDOWS_PUBLISHER $env:SHIFTBOX_WINDOWS_CERT_THUMBPRINT $env:SHIFTBOX_WINDOWS_TIMESTAMP_URL
        $null = Get-Command signtool.exe -CommandType Application -ErrorAction Stop
    }
    $compiler = Join-Path $stage 'compiler'
    $process = Start-Process -FilePath $InnoInstaller -Wait -PassThru -WindowStyle Hidden -ArgumentList @(
        '/PORTABLE=1', '/CURRENTUSER', '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/NOICONS', "/DIR=`"$compiler`""
    )
    if ($process.ExitCode -ne 0) { throw "Inno Setup bootstrap exited with $($process.ExitCode)." }

    $env:GOOS = 'windows'
    $env:GOARCH = if ($Architecture -eq 'x64') { 'amd64' } else { 'arm64' }
    $env:CGO_ENABLED = '0'
    $helper = Join-Path $stage 'shiftbox-helper.exe'
    & go -C $repo build -trimpath -buildvcs=true -ldflags '-H=windowsgui' -o $helper ./cmd/shiftbox-helper
    if ($LASTEXITCODE -ne 0) { throw 'Native Windows helper build failed.' }

    # Read the build's own provenance. The producer must check out the exact
    # requested revision without local source changes before packaging it.
    $metadata = & go version -m $helper
    if ($LASTEXITCODE -ne 0) { throw 'Could not read the helper build metadata.' }
    foreach ($expected in "GOARCH=$env:GOARCH", 'GOOS=windows', "vcs.revision=$SourceRevision", 'vcs.modified=false') {
        if (!($metadata -match ('\sbuild\s+' + [regex]::Escape($expected) + '$'))) {
            throw "The helper build does not match $expected."
        }
    }
    Assert-PeArchitecture $helper $Architecture
    $signArgs = @()
    if (!$Unsigned) {
        Set-ReleaseSignature $helper
        $signScript = Join-Path $PSScriptRoot 'signing.ps1'
        $shell = (Get-Process -Id $PID).Path
        $signCommand = '/Sshiftbox=$q' + $shell + '$q -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File $q' + $signScript + '$q $f'
        $signArgs = @('/DSignHelper', $signCommand)
    }
    & "$compiler/ISCC.exe" @signArgs "/DHelperVersion=$Version" "/DTargetArch=$Architecture" "/DPayload=$helper" "/DHelperConfig=$stage\shiftbox-helper.json" `
        "/O$stage" "$PSScriptRoot/helper.iss"
    if ($LASTEXITCODE -ne 0) { throw 'Windows installer compilation failed.' }
    # Both installers use Inno's x64 setup host, with the native OS gate in helper.iss.
    Assert-PeArchitecture (Join-Path $stage $filename) 'x64'
    if (!$Unsigned) { Confirm-SignedFile (Join-Path $stage $filename) }
    $digest = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $stage $filename)).Hash.ToLowerInvariant()
    $null = [IO.Directory]::CreateDirectory($output)
    [IO.File]::Move((Join-Path $stage $filename), $destination)
    Write-Output "$digest  $filename"
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $oldOS, $oldArch, $oldCgo
    # Stage is always a newly allocated direct child of the user temp folder.
    $actual = (Resolve-Path -LiteralPath $stage).Path
    if ((Split-Path -Parent $actual) -eq [IO.Path]::GetTempPath().TrimEnd('\') -and
        (Split-Path -Leaf $actual) -match '^shiftbox-build-[0-9a-f-]{36}$') {
        Remove-Item -LiteralPath $actual -Force -Recurse
    }
}
