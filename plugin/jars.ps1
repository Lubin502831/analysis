# 供 build.ps1 / demo.ps1 共用的小函数。

# 按正则列出目录下的 jar 并返回完整路径。
# 不用 Get-ChildItem -Filter:它走文件系统通配符,不支持 [0-9] 这类字符类。
function Find-Jars([string]$Directory, [string]$Pattern) {
    if (-not (Test-Path -LiteralPath $Directory)) { return @() }
    return @(Get-ChildItem -LiteralPath $Directory -File |
        Where-Object { $_.Name -match $Pattern } |
        Sort-Object Name |
        ForEach-Object { $_.FullName })
}

# 文件是否正被别的程序占用(占用时写不进去,也改不了名)。文件不存在时视为未占用。
function Test-FileLocked([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return $false }
    try {
        $probe = [System.IO.File]::Open($Path, 'Open', 'ReadWrite', 'None')
        $probe.Close()
        return $false
    } catch {
        return $true
    }
}
