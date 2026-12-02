param(
    [Parameter(Mandatory)][string]$Destination,
    [string]$ControllerOrigin
)
$ErrorActionPreference = 'Stop'
$settings = @{ portable = $true }
if ($ControllerOrigin) {
    $uri = $null
    if ($ControllerOrigin -cnotmatch '\Ahttps://[^/?#@\s\\]+/?\z' -or
        ![uri]::TryCreate($ControllerOrigin, [UriKind]::Absolute, [ref]$uri)) {
        throw 'Provide the controller HTTPS origin without a path, query, or credentials.'
    }
    $settings = @{ origin = $uri.GetLeftPart([UriPartial]::Authority) }
}
[IO.File]::WriteAllText($Destination, ($settings | ConvertTo-Json -Compress))
