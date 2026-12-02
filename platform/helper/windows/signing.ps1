param([string]$File)
$ErrorActionPreference = 'Stop'

function Assert-SigningInputs($Publisher, $Thumbprint, $Timestamp) {
    $uri = $null
    if ([string]::IsNullOrWhiteSpace($Publisher) -or $Thumbprint -notmatch '^[0-9a-fA-F]{40}$' -or
        ![uri]::TryCreate($Timestamp, [UriKind]::Absolute, [ref]$uri) -or $uri.Scheme -ne 'https') {
        throw 'Configure the expected publisher, certificate thumbprint and HTTPS timestamp service on the protected signer.'
    }
}

function Assert-PublisherSignature($Signature, $Publisher, $Thumbprint) {
    if ($Signature.Status -ne 'Valid' -or !$Signature.TimeStamperCertificate -or
        $Signature.SignerCertificate.Subject -cne $Publisher -or $Signature.SignerCertificate.Thumbprint -ne $Thumbprint) {
        throw 'Authenticode publisher or timestamp verification failed.'
    }
}

function Assert-PeArchitecture([string]$Path, [ValidateSet('arm64','x64')]$Architecture) {
    $reader = [IO.BinaryReader]::new([IO.File]::OpenRead($Path))
    try {
        if ($reader.ReadUInt16() -ne 0x5a4d) { throw 'Missing DOS header in Windows binary.' }
        $reader.BaseStream.Position = 60
        $reader.BaseStream.Position = $reader.ReadUInt32()
        if ($reader.ReadUInt32() -ne 0x4550) { throw 'Missing PE header in Windows binary.' }
        $expected = if ($Architecture -eq 'arm64') { 0xaa64 } else { 0x8664 }
        if ($reader.ReadUInt16() -ne $expected) { throw "Unexpected PE architecture for $Architecture in $Path" }
    } finally { $reader.Dispose() }
}

function Confirm-SignedFile([string]$Path) {
    & signtool.exe verify /pa /all /tw $Path
    if ($LASTEXITCODE -ne 0) { throw "SignTool verification failed for $Path" }
    Assert-PublisherSignature (Get-AuthenticodeSignature -LiteralPath $Path) `
        $env:SHIFTBOX_WINDOWS_PUBLISHER $env:SHIFTBOX_WINDOWS_CERT_THUMBPRINT
}

function Set-ReleaseSignature([string]$Path) {
    Assert-SigningInputs $env:SHIFTBOX_WINDOWS_PUBLISHER $env:SHIFTBOX_WINDOWS_CERT_THUMBPRINT $env:SHIFTBOX_WINDOWS_TIMESTAMP_URL
    # SignTool selects a certificate backed by the protected runner's key provider.
    # The thumbprint is an identifier. No private key enters the build directory.
    & signtool.exe sign /sha1 $env:SHIFTBOX_WINDOWS_CERT_THUMBPRINT /fd SHA256 `
        /tr $env:SHIFTBOX_WINDOWS_TIMESTAMP_URL /td SHA256 $Path
    if ($LASTEXITCODE -ne 0) { throw "Authenticode signing failed for $Path" }
    Confirm-SignedFile $Path
}

# ISCC invokes this entry point for both its generated uninstaller and Setup.
if ($MyInvocation.InvocationName -ne '.') { Set-ReleaseSignature $File }
