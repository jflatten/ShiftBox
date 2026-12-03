param([switch]$BuildInstallers)
$ErrorActionPreference = 'Stop'

# Controller-specific and portable installers both carry an explicit configuration.
$config = New-TemporaryFile
try {
    & "$PSScriptRoot/controller-config.ps1" -Destination $config.FullName -ControllerOrigin 'https://controller.example.test:8443/'
    if ((Get-Content -Raw $config.FullName | ConvertFrom-Json).origin -ne 'https://controller.example.test:8443') {
        throw 'Installer configuration lost the controller origin.'
    }
    & "$PSScriptRoot/controller-config.ps1" -Destination $config.FullName
    if ((Get-Content -Raw $config.FullName | ConvertFrom-Json).portable -ne $true) { throw 'Missing portable configuration.' }
    try {
        & "$PSScriptRoot/controller-config.ps1" -Destination $config.FullName -ControllerOrigin 'https://controller.example.test/account/'
        throw 'Accepted a page URL.'
    } catch { if ($_.Exception.Message -notlike '*HTTPS origin*') { throw } }
} finally {
    Remove-Item -LiteralPath $config.FullName
}

# A substituted compiler distribution must fail verification before anything can run.
$fixture = New-TemporaryFile
try {
    [IO.File]::WriteAllText($fixture.FullName, 'fixture with the wrong digest')
    try {
        & "$PSScriptRoot/package.ps1" -Version 1.0.0 -Architecture arm64 -SourceRevision ('0' * 40) `
            -InnoInstaller $fixture.FullName -OutputDirectory $fixture.DirectoryName
        throw 'Packaging accepted an unverified compiler.'
    } catch {
        if ($_.Exception.Message -notlike '*Inno Setup 7.1.1 SHA-256 mismatch*') { throw }
    }
} finally {
    Remove-Item -LiteralPath $fixture.FullName
}

# The x64 package must reject Windows ARM64 even when x64 emulation is available.
$recipe = Get-Content -Raw -LiteralPath "$PSScriptRoot/helper.iss"
foreach ($guard in 'ArchitecturesAllowed=x64os', 'ArchitecturesAllowed=arm64', 'PrivilegesRequired=lowest') {
    if (!$recipe.Contains($guard)) { throw "Installer is missing $guard" }
}

# Setup must register startup even when the first launch is deferred or interrupted.
$startup = 'Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "ShiftBox Local Helper"; ValueData: """{app}\shiftbox-helper.exe"" run"; Flags: uninsdeletevalue'
if (!$recipe.Contains($startup) -or !$recipe.Contains('DestName: "shiftbox-helper.ico"')) {
    throw 'Setup must install the tray icon and register the quoted helper for sign-in.'
}

# Both a standard user and an administrator can install in their own profile.
# An administrator token must not cause Setup to exit during initialization.
$initialize = [regex]::Match($recipe, '(?is)function InitializeSetup\b.*?\r?\nend;').Value
if ($initialize -match '\bIsAdmin\b' -or !$recipe.Contains('DefaultDirName={localappdata}\Programs\ShiftBox Local Helper')) {
    throw 'Setup must accept administrators and standard users with the same per-user destination.'
}
# Fresh installs and updates must launch the helper even when Setup was explicitly elevated.
$postInstall = [regex]::Match($recipe, '(?s)procedure CurStepChanged\b.*?\r?\nend;').Value
if (!$postInstall.Contains('ssPostInstall') -or !$postInstall.Contains("RunInstalledHelper('run'") -or
    $postInstall -match '\bIsAdmin\b|\bWizardSilent\b') {
    throw 'Setup must launch the helper automatically for both standard and elevated installations.'
}

# Upgrade must only stop the existing helper. Explicit uninstall gates file
# and registration deletion on successful cleanup after the user confirms.
$upgrade = [regex]::Match($recipe, '(?s)function PrepareToInstall\b.*?\r?\nend;').Value
$uninstall = [regex]::Match($recipe, '(?s)procedure CurUninstallStepChanged\b.*?\r?\nend;').Value
if (!$upgrade.Contains("'maintenance stop'") -or $upgrade.Contains("'maintenance uninstall'")) {
    throw 'Upgrade must stop the installed helper without cleaning its state.'
}
# An elevated upgrade must signal older elevated runners before checking their file lock.
$maintenance = [regex]::Match($recipe, '(?s)function RunMaintenance\b.*?\r?\nend;').Value
if ($maintenance -notmatch '(?s)if IsAdmin then StopInstalledRunner\(Helper\).*?TFileStream.Create' -or
    !$maintenance.Contains('RunInstalledHelper(Command, True)')) {
    throw 'Setup must stop the installed runner before replacing its executable.'
}
if (!$uninstall.Contains('usUninstall') -or !$uninstall.Contains("'maintenance uninstall'") -or !$uninstall.Contains('Abort')) {
    throw 'Uninstall must retain the installed helper when cleanup is unsuccessful.'
}
# A clean checkout on hosted Windows must produce real unsigned installers of both
# architectures without a certificate, including when the output path has spaces.
if ($BuildInstallers) {
    $revision = (git -C "$PSScriptRoot/../../.." rev-parse HEAD).Trim()
    $out = Join-Path ([IO.Path]::GetTempPath()) ("ShiftBox installers " + [guid]::NewGuid())
    try {
        foreach ($arch in 'x64', 'arm64') {
            & "$PSScriptRoot/package.ps1" -Version 1.0.0 -Architecture $arch -SourceRevision $revision -OutputDirectory $out -Unsigned
            $file = Join-Path $out "ShiftBox-Local-Helper-windows-$arch.exe"
            if ((Get-AuthenticodeSignature -LiteralPath $file).Status -ne 'NotSigned') {
                throw "Expected an unsigned $arch installer."
            }
        }
    } finally {
        if (Test-Path -LiteralPath $out) { Remove-Item -LiteralPath $out -Force -Recurse }
    }
}
Write-Output 'Windows helper packaging gates passed.'
