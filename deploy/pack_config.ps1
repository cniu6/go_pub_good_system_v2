# pack_config.ps1 <config.yaml> [AdminEntry]
# 打包用：把 config 切到生产形态
#   - system.mode=product（develop 下 hggen 找 config/hack/config.yaml 会 Fatalf）
#   - system/db debug=false
#   - 传入 AdminEntry 时同步隐藏后台：router.admin.prefix / websocket.prefix
#     / server.openapiPath / swaggerPath 全部挂到 /<Entry> 下
param(
    [Parameter(Mandatory=$true)][string]$Path,
    [string]$Entry = ""
)

if (-not (Test-Path $Path)) { Write-Error "config not found: $Path"; exit 1 }

$c = [IO.File]::ReadAllText($Path)          # UTF-8 (无BOM) 读取
$c = $c -replace 'mode:\s*"(?:develop|not-set|testing|staging)"', 'mode: "product"'
$c = $c -replace '(?m)^  debug:\s*true',    '  debug: false'      # system.debug
$c = $c -replace '(?m)^    debug:\s*true',  '    debug: false'    # database.default.debug

if ($Entry -ne "") {
    $e = "/" + $Entry.Trim('/')
    $c = $c -replace '(?m)^    prefix: "/admin"',    "    prefix: `"$e`""
    $c = $c -replace '(?m)^    prefix: "/socket"',   "    prefix: `"$e/socket`""
    $c = $c -replace '(?m)^  openapiPath: "/api.json"', "  openapiPath: `"$e/api.json`""
    $c = $c -replace '(?m)^  swaggerPath: "/swagger"',  "  swaggerPath: `"$e/swagger`""
}

[IO.File]::WriteAllText($Path, $c)          # UTF-8 (无BOM) 写回
exit 0
