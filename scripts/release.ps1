<#
.SYNOPSIS
  Packs maillens for deployment: a folder and a zip in release\ with the program, the example settings and the documentation.

.DESCRIPTION
  Builds with scripts\build.ps1 (go vet and go test first, unless -SkipTests), then puts into
  release\maillens-<version>-windows-amd64\ :

    maillens.exe
    config\maillens.example.json     (copy it to config\maillens.json on the target machine and edit it)
config\client.example.json       (for the computers of people who sync with the client: copy it to config\client.json with
                                 the address of the page, and do not give them a config\maillens.json)
    README.md, VERSION, docs\          (without what only stays in the repository: the logo options that were not chosen,
                                      docs\logo-alternatives.md and docs\logo-alternatives\)
    BUILDINFO.txt                    (version, commit, build date, Go version and the SHA256 of the program)

  and makes release\maillens-<version>-windows-amd64.zip and release\SHA256SUMS.txt next to the folder.

  With the key of the automatic update it also makes the release that the services read (docs\auto_update.md):
  release\cd\maillens.exe and its manifest release\cd\maillens.json, signed with the key. The key comes from
  -UpdateKey, else from the variable MAILLENS_UPDATE_KEY, else from update.hmac_key of config\maillens.json of this
  repository (that file is never packed); without a key there is no release for the automatic update, only a warning.
  The key is never printed. To publish: copy release\cd\maillens.exe into the release folder of the server
  (update.release_dir), then release\cd\maillens.json: the program first, the manifest last.

  The settings of this machine (config\maillens.json: it holds the database password), the logs and the attachment
  folder are never copied: the script stops when it finds a password or a mail setting file in the package.

  To deploy: copy the folder (or unpack the zip) to the other machine, copy config\maillens.example.json to
  config\maillens.json, edit it, run  maillens.exe check  and then  maillens.exe serve  from a normal (not administrator)
  terminal.

.PARAMETER OutDir
  Folder for the packages. Default: release (below the repository folder, ignored by git).

.PARAMETER Version
  Version to build in. Default: the content of the VERSION file.

.PARAMETER SkipTests
  Do not run go vet and go test.

.PARAMETER NoZip
  Only make the folder.

.PARAMETER UpdateKey
  The key that signs the release of the automatic update (update.hmac_key of the services). See above for the other
  places it is taken from.

.PARAMETER KeyConfig
  A settings file whose update.hmac_key signs the release, in place of config\maillens.json of this repository. Nothing
  else is taken from it.

.PARAMETER PublishDir
  For CI, where nobody looks: also put the program and its manifest into this release folder, the program first and the
  manifest last, but only when the version is newer than the one that is published there. The same version leaves the
  folder as it is and is no error; an older one, a folder without a manifest, or no key is an error.

.EXAMPLE
  .\scripts\release.ps1
  .\scripts\release.ps1 -SkipTests -NoZip
#>
[CmdletBinding()]
param(
    [string] $OutDir = 'release',
    [string] $Version = '',
    [switch] $SkipTests,
    [switch] $NoZip,
    [string] $UpdateKey = '',
    [string] $KeyConfig = '',
    [string] $PublishDir = ''
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

if (-not $Version) { $Version = (Get-Content (Join-Path $root 'VERSION') -Raw).Trim() }
if ($Version -notmatch '^\d+\.\d+\.\d+$') { throw "VERSION '$Version' is not major.minor.patch" }

if (-not [System.IO.Path]::IsPathRooted($OutDir)) { $OutDir = Join-Path $root $OutDir }
$OutDir = [System.IO.Path]::GetFullPath($OutDir)
$name = "maillens-$Version-windows-amd64"
$pkg = Join-Path $OutDir $name
if (-not $pkg.StartsWith($OutDir, [System.StringComparison]::OrdinalIgnoreCase)) { throw "refusing to work outside $OutDir" }

# what is being packed
$commit = 'unknown'
$dirty = ''
$git = Get-Command git -ErrorAction SilentlyContinue
if ($git) {
    $c = (& git rev-parse --short HEAD 2>$null)
    if ($LASTEXITCODE -eq 0 -and $c) { $commit = $c.Trim() }
    $s = (& git status --porcelain 2>$null)
    if ($s) { $dirty = ' (with uncommitted changes)'; Write-Warning 'The working tree has uncommitted changes: the package is not the content of the commit.' }
}

# a clean folder for this version
if (Test-Path -LiteralPath $pkg) { Remove-Item -LiteralPath $pkg -Recurse -Force }
$zip = "$pkg.zip"
if (Test-Path -LiteralPath $zip) { Remove-Item -LiteralPath $zip -Force }
New-Item -ItemType Directory -Force -Path (Join-Path $pkg 'config') | Out-Null
New-Item -ItemType Directory -Force -Path (Join-Path $pkg 'docs') | Out-Null

# the program
$buildArgs = @{ OutDir = $pkg; Version = $Version }
if ($SkipTests) { $buildArgs['SkipTests'] = $true }
& (Join-Path $PSScriptRoot 'build.ps1') @buildArgs
$exe = Join-Path $pkg 'maillens.exe'
if (-not (Test-Path -LiteralPath $exe)) { throw 'the build did not produce maillens.exe' }
$reported = (& $exe version | Out-String).Trim()
if ($reported -ne "maillens $Version") { throw "the program says '$reported', expected 'maillens $Version'" }

# the files that go with it
Copy-Item -LiteralPath (Join-Path $root 'config\maillens.example.json') -Destination (Join-Path $pkg 'config')
Copy-Item -LiteralPath (Join-Path $root 'config\client.example.json') -Destination (Join-Path $pkg 'config')
Copy-Item -LiteralPath (Join-Path $root 'README.md') -Destination $pkg
Copy-Item -LiteralPath (Join-Path $root 'VERSION') -Destination $pkg
# the documentation, except what only stays in the repository (the logo options that were not chosen)
$docsOnlyInRepository = @('logo-alternatives', 'logo-alternatives.md')
Get-ChildItem -LiteralPath (Join-Path $root 'docs') |
    Where-Object { $docsOnlyInRepository -notcontains $_.Name } |
    ForEach-Object { Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $pkg 'docs') -Recurse }

$exeHash = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLower()
$goVersion = 'unknown'
$goCmd = Get-Command go -ErrorAction SilentlyContinue
if ($goCmd) { $goVersion = (& go version).Trim() }
@(
    "maillens $Version",
    "commit: $commit$dirty",
    "built: $((Get-Date).ToUniversalTime().ToString('yyyy-MM-dd HH:mm:ss')) UTC on $env:COMPUTERNAME",
    "go: $goVersion",
    "maillens.exe sha256: $exeHash"
) | Set-Content -LiteralPath (Join-Path $pkg 'BUILDINFO.txt') -Encoding ASCII

# nothing private may be in the package
$bad = Get-ChildItem -LiteralPath $pkg -Recurse -File | Where-Object { $_.Name -ieq 'maillens.json' -or $_.Extension -in '.log', '.pst', '.ost' }
if ($bad) { throw "the package holds a file that must not leave this machine: $($bad[0].FullName)" }
$stay = @(Get-ChildItem -LiteralPath (Join-Path $pkg 'docs') -Recurse -Force | Where-Object { $docsOnlyInRepository -contains $_.Name })
if ($stay.Count -gt 0) { throw "the package holds something that stays in the repository: $($stay[0].FullName)" }
$example = Get-Content -LiteralPath (Join-Path $pkg 'config\maillens.example.json') -Raw
if ($example -notmatch '"password"\s*:\s*""') { throw 'config\maillens.example.json holds a password' }
if ($example -match '"(password|dash_api_key|dash_api_salt|sso_key)"\s*:\s*"[^"]') { throw 'config\maillens.example.json holds a password, a salt or a key' }

# the zip and the checksums
$sums = @()
if (-not $NoZip) {
    # .NET directly: Compress-Archive of Windows PowerShell 5.1 failed once on a freshly built program
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [System.IO.Compression.ZipFile]::CreateFromDirectory($pkg, $zip, [System.IO.Compression.CompressionLevel]::Optimal, $true)
    $sums += "$((Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLower())  $name.zip"
}
$sums += "$exeHash  $name\maillens.exe"
$sums | Set-Content -LiteralPath (Join-Path $OutDir 'SHA256SUMS.txt') -Encoding ASCII

# the release of the automatic update: the program and its signed manifest, outside the package
$key = $UpdateKey
if (-not $key) { $key = $env:MAILLENS_UPDATE_KEY }
$localConfig = Join-Path $root 'config\maillens.json'
if ($KeyConfig) {
    if (-not (Test-Path -LiteralPath $KeyConfig -PathType Leaf)) { throw "the settings file of -KeyConfig is not there: $KeyConfig" }
    $localConfig = $KeyConfig
}
if (-not $key -and (Test-Path -LiteralPath $localConfig)) {
    try {
        $local = Get-Content -LiteralPath $localConfig -Raw | ConvertFrom-Json
        if ($local.update -and $local.update.hmac_key) { $key = "$($local.update.hmac_key)".Trim() }
    } catch { Write-Warning "$localConfig cannot be read for update.hmac_key: $($_.Exception.Message)" }
}
$cd = Join-Path $OutDir 'cd'
$manifestFile = Join-Path $cd 'maillens.json'
if ($key) {
    $size = (Get-Item -LiteralPath $exe).Length
    $utf8 = New-Object System.Text.UTF8Encoding($false)
    $mac = New-Object System.Security.Cryptography.HMACSHA256
    $mac.Key = $utf8.GetBytes($key)
    $signature = -join ($mac.ComputeHash($utf8.GetBytes("$Version|$exeHash|$size")) | ForEach-Object { $_.ToString('x2') })
    $mac.Dispose()
    New-Item -ItemType Directory -Force -Path $cd | Out-Null
    $previous = $null
    if (Test-Path -LiteralPath $manifestFile) { try { $previous = Get-Content -LiteralPath $manifestFile -Raw | ConvertFrom-Json } catch { $previous = $null } }
    if ($previous -and $previous.latest_version -eq $Version -and $previous.sha256 -ne $exeHash) {
        Write-Warning "The release in $cd had the version $Version as well, with another program: services that run $Version do not update to it. Raise the version to release a new one."
    }
    Copy-Item -LiteralPath $exe -Destination (Join-Path $cd 'maillens.exe') -Force
    $manifest = [ordered]@{ latest_version = $Version; sha256 = $exeHash; package_url = 'maillens.exe'; size = [int64] $size; hmac = $signature }
    [System.IO.File]::WriteAllText($manifestFile, (($manifest | ConvertTo-Json) + "`n"), $utf8)
} else {
    Write-Warning 'No key for the automatic update (-UpdateKey, MAILLENS_UPDATE_KEY or update.hmac_key of config\maillens.json): no release in release\cd was made.'
}

# unattended: into the folder the services read, only a newer version, because a service installs a lower one as well
$published = ''
if ($PublishDir) {
    if (-not $key) { throw 'nothing was published: there is no key to sign with (-KeyConfig, -UpdateKey or MAILLENS_UPDATE_KEY)' }
    $PublishDir = [System.IO.Path]::GetFullPath($PublishDir)
    $target = Join-Path $PublishDir 'maillens.json'
    if (-not (Test-Path -LiteralPath $target -PathType Leaf)) { throw "nothing was published: there is no maillens.json in $PublishDir. Publish the first release there by hand" }
    $there = "$((Get-Content -LiteralPath $target -Raw | ConvertFrom-Json).latest_version)"
    $oldVersion = $null
    if (-not [version]::TryParse($there, [ref]$oldVersion)) { throw "nothing was published: the version $Version cannot be compared with the published '$there'" }
    if ([version]$Version -lt $oldVersion) { throw "nothing was published: $Version is older than the published $there. Go back by hand" }
    if ([version]$Version -eq $oldVersion) {
        $published = "Nothing to do: version $Version is published already in $PublishDir"
    } else {
        $copying = Join-Path $PublishDir 'maillens.copying.exe'
        try {
            Copy-Item -LiteralPath $exe -Destination $copying -Force
            Move-Item -LiteralPath $copying -Destination (Join-Path $PublishDir 'maillens.exe') -Force
            Copy-Item -LiteralPath $manifestFile -Destination "$target.tmp" -Force
            Move-Item -LiteralPath "$target.tmp" -Destination $target -Force
        } finally {
            Remove-Item -LiteralPath $copying, "$target.tmp" -Force -ErrorAction SilentlyContinue
        }
        $published = "Published version $Version in $PublishDir, in place of $there"
    }
}

Write-Host ''
Write-Host "== release $Version ($commit$dirty)"
Write-Host "   folder: $pkg"
if (-not $NoZip) { Write-Host ("   zip:    {0} ({1:N1} MB)" -f $zip, ((Get-Item -LiteralPath $zip).Length / 1MB)) }
Write-Host "   sums:   $(Join-Path $OutDir 'SHA256SUMS.txt')"
if ($published) { Write-Host "   $published" }
if ($key) {
    Write-Host "   update: $cd (maillens.exe and its signed manifest maillens.json)"
    Write-Host '           publish: copy maillens.exe into update.release_dir of the server first, maillens.json last'
}
