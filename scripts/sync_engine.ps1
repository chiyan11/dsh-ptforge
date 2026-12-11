# Keep the plugin's bundled engine identical to the working copy.
param([string]$Root = (Split-Path -Parent $PSScriptRoot))
$src = Join-Path $Root 'ptforge'
$dst = Join-Path $Root 'packages\dsh-ptforge\engine\ptforge'
if (-not (Test-Path $src)) { throw "missing source package: $src" }
New-Item -ItemType Directory -Force -Path $dst | Out-Null
Get-ChildItem $src -Recurse -File |
    Where-Object { $_.FullName -notmatch '__pycache__' } |
    ForEach-Object {
        $rel = $_.FullName.Substring($src.Length + 1)
        $target = Join-Path $dst $rel
        New-Item -ItemType Directory -Force -Path (Split-Path $target) | Out-Null
        Copy-Item $_.FullName $target -Force
    }
# Keep the Go engine's embedded copy of these assets byte-identical too.
# assets.go / sync_test.go are Go sources and are not touched here.
$assetSrc = Join-Path $src 'assets'
$assetDst = Join-Path $Root 'goengine\assets'
if (Test-Path $assetSrc) {
    New-Item -ItemType Directory -Force -Path $assetDst | Out-Null
    Copy-Item (Join-Path $assetSrc 'skeleton_8.1.1.xml') (Join-Path $assetDst 'skeleton_8.1.1.xml') -Force
    Copy-Item (Join-Path $assetSrc 'port_names.json') (Join-Path $assetDst 'port_names.json') -Force
    $tplDst = Join-Path $assetDst 'templates'
    New-Item -ItemType Directory -Force -Path $tplDst | Out-Null
    Copy-Item (Join-Path $assetSrc 'templates\*') $tplDst -Recurse -Force
}

$count = (Get-ChildItem $dst -Recurse -File).Count
$size = (Get-ChildItem $dst -Recurse -File | Measure-Object Length -Sum).Sum
"synced {0} files ({1:N2} MB)" -f $count, ($size / 1MB)
