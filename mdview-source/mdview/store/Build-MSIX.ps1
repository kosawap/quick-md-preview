[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [string] $IdentityName,
    [Parameter(Mandatory)]
    [string] $Publisher,
    [Parameter(Mandatory)]
    [string] $PublisherDisplayName,
    [Parameter(Mandatory)]
    [string] $OutputPath,
    [string] $DisplayName = 'Quick MD preview',
    [ValidatePattern('^\d+\.\d+\.\d+\.0$')]
    [string] $Version = '1.0.0.0',
    [string] $Go = 'go.exe',
    [string] $MakeAppx = 'makeappx.exe'
)

$ErrorActionPreference = 'Stop'
$goCommand = (Get-Command $Go -CommandType Application).Source
$makeAppxCommand = (Get-Command $MakeAppx -CommandType Application).Source
$source = Split-Path -Parent $PSScriptRoot
$output = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputPath)
if ([IO.Path]::GetExtension($output) -ine '.msix' -or (Test-Path -LiteralPath $output)) {
    throw 'Provide an unused output path ending in .msix.'
}
if (-not (Test-Path -LiteralPath (Split-Path -Parent $output) -PathType Container)) {
    throw 'The output directory must exist.'
}

$target = & $goCommand env GOOS GOARCH
if ($LASTEXITCODE -ne 0 -or ($target -join '/') -ne 'windows/amd64') {
    throw 'The package requires a Go toolchain targeting windows/amd64.'
}

$tempRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd([IO.Path]::DirectorySeparatorChar)
$stage = [IO.Path]::GetFullPath((Join-Path $tempRoot ('mdview-msix-' + [guid]::NewGuid().ToString('N'))))
if (-not [string]::Equals((Split-Path -Parent $stage), $tempRoot, [StringComparison]::OrdinalIgnoreCase)) {
    throw 'The staging directory must be a direct child of the temporary directory.'
}
New-Item -ItemType Directory -Path $stage | Out-Null
$packed = Join-Path $stage 'output.msix'
try {
    $content = Join-Path $stage 'package'
    $assets = Join-Path $content 'Assets'
    New-Item -ItemType Directory -Path $assets | Out-Null
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'ThirdPartyNotices.txt') -Destination $content
    $exe = Join-Path $content 'MDDarkPreview.exe'
    Push-Location -LiteralPath $source
    try {
        & $goCommand build -trimpath -ldflags "-s -w -H windowsgui -X main.appVersion=$Version" -o $exe .
        if ($LASTEXITCODE -ne 0) { throw "Go build failed with exit code $LASTEXITCODE." }
    } finally {
        Pop-Location
    }

    [xml] $manifest = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'AppxManifest.xml') -Raw -Encoding UTF8
    $manifest.Package.Identity.Name = $IdentityName
    $manifest.Package.Identity.Publisher = $Publisher
    $manifest.Package.Identity.Version = $Version
    $manifest.Package.Properties.DisplayName = $DisplayName
    $manifest.Package.Properties.PublisherDisplayName = $PublisherDisplayName
    $manifest.Package.Applications.Application.VisualElements.DisplayName = $DisplayName
    $manifest.Package.Applications.Application.Extensions.Extension |
        Where-Object Category -eq 'windows.startupTask' |
        ForEach-Object { $_.StartupTask.DisplayName = $DisplayName }
    $manifest.Save((Join-Path $content 'AppxManifest.xml'))

    Add-Type -AssemblyName System.Drawing
    $icon = [Drawing.Image]::FromFile((Join-Path $source 'web\favicon.png'))
    try {
        $logos = @{ 'StoreLogo.png' = 50; 'Square44x44Logo.png' = 44; 'Square150x150Logo.png' = 150 }
        foreach ($filename in $logos.Keys) {
            $size = $logos[$filename]
            $bitmap = [Drawing.Bitmap]::new($size, $size)
            try {
                $graphics = [Drawing.Graphics]::FromImage($bitmap)
                try {
                    $graphics.InterpolationMode = [Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
                    $graphics.DrawImage($icon, 0, 0, $size, $size)
                } finally {
                    $graphics.Dispose()
                }
                $bitmap.Save((Join-Path $assets $filename), [Drawing.Imaging.ImageFormat]::Png)
            } finally {
                $bitmap.Dispose()
            }
        }
    } finally {
        $icon.Dispose()
    }

    & $makeAppxCommand pack /d $content /p $packed
    if ($LASTEXITCODE -ne 0) { throw "MakeAppx failed with exit code $LASTEXITCODE." }
    [IO.File]::Copy($packed, $output)
    Get-Item -LiteralPath $output
} finally {
    Remove-Item -LiteralPath $stage -Recurse -Force
}
