$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/signing.ps1"

# Even a valid signature from another publisher, or an untimestamped one from
# our publisher, must prevent the installer from entering the controller build.
$expected = 'CN=Example Pilot Publisher'
$thumb = '1' * 40
foreach ($case in @(
    @{ Subject = 'CN=Unrelated Publisher'; Timestamp = $true },
    @{ Subject = $expected; Timestamp = $false }
)) {
    $signature = [pscustomobject]@{
        Status = 'Valid'
        SignerCertificate = @{ Subject = $case.Subject; Thumbprint = $thumb }
        TimeStamperCertificate = $case.Timestamp
    }
    try {
        Assert-PublisherSignature $signature $expected $thumb
        throw 'A rejected signature passed verification.'
    } catch {
        if ($_.Exception.Message -notlike '*publisher or timestamp verification failed*') { throw }
    }
}

# Protected jobs must provide every signing input before a signer can be used.
try {
    Assert-SigningInputs '' $thumb 'https://timestamp.example.test'
    throw 'Missing publisher accepted.'
} catch {
    if ($_.Exception.Message -notlike '*protected signer*') { throw }
}
# Inno's x64 host can install native ARM64 files. Verify the actual payload
# machine field separately so a mislabeled x64 payload cannot be signed for ARM.
$fixture = New-TemporaryFile
try {
    $pe = New-Object byte[] 256
    $pe[0] = 0x4d
    $pe[1] = 0x5a
    $pe[60] = 128
    $pe[128] = 0x50
    $pe[129] = 0x45
    $pe[132] = 0x64
    $pe[133] = 0x86
    [IO.File]::WriteAllBytes($fixture.FullName, $pe)
    Assert-PeArchitecture $fixture.FullName 'x64'
    try {
        Assert-PeArchitecture $fixture.FullName 'arm64'
        throw 'Accepted x64 payload as ARM64.'
    } catch {
        if ($_.Exception.Message -notlike '*unexpected PE architecture*') { throw }
    }
} finally { Remove-Item -LiteralPath $fixture.FullName }
Write-Output 'Protected signing gates passed.'
