<#
    DEPRECATED: build.bat now uses server/tools/packrelease for safe, isolated
    config merging. This script is kept only for manual -ValidateOnly checks of
    web/.env.production and web/dist. It never writes config.yaml.
#>
param(
    [string]$Path,
    [Parameter(Mandatory=$true)][string]$FrontendEnvPath,
    [string]$FrontendDistPath,
    [switch]$ValidateOnly
)

$ErrorActionPreference = 'Stop'

function Read-EnvValue {
    param([string]$EnvPath, [string]$Name)

    if (-not (Test-Path -LiteralPath $EnvPath -PathType Leaf)) {
        throw "找不到生产环境文件：$EnvPath"
    }

    $values = [System.Collections.Generic.List[string]]::new()
    foreach ($line in [IO.File]::ReadAllLines($EnvPath, [Text.Encoding]::UTF8)) {
        $line = $line.Trim().TrimStart([char]0xFEFF)
        if (-not $line -or $line.StartsWith('#')) { continue }
        $match = [regex]::Match($line, '^(?:export\s+)?(?<key>[A-Za-z_][A-Za-z0-9_]*)\s*=\s*(?<value>.*)$')
        if (-not $match.Success -or $match.Groups['key'].Value -ne $Name) { continue }
        if ($values.Count -gt 0) { throw "$Name 在 $EnvPath 中重复配置" }

        $raw = $match.Groups['value'].Value.Trim()
        $value = $raw
        if ($raw.Length -gt 0 -and ($raw[0] -eq [char]34 -or $raw[0] -eq [char]39)) {
            $quote = $raw[0]
            $closing = $raw.IndexOf($quote, 1)
            if ($closing -lt 0) { throw "$Name 在 $EnvPath 中引号未闭合" }
            $value = $raw.Substring(1, $closing - 1)
            $suffix = $raw.Substring($closing + 1).Trim()
            if ($suffix -and -not $suffix.StartsWith('#')) { throw "$Name 在 $EnvPath 中引号后含有无效内容" }
        } else {
            $comment = [regex]::Match($raw, '\s+#')
            if ($comment.Success) { $value = $raw.Substring(0, $comment.Index).Trim() }
        }
        if ([string]::IsNullOrWhiteSpace($value)) { throw "$Name 在 $EnvPath 中不能为空" }
        [void]$values.Add($value)
    }

    if ($values.Count -ne 1) { throw "$Name 必须且只能在 $EnvPath 中配置一次（找到 $($values.Count) 个）" }
    return $values[0]
}

function ConvertTo-RoutePrefix {
    param([string]$Value, [string]$Name)

    if (-not $Value.StartsWith('/') -or $Value.StartsWith('//') -or
        $Value.IndexOf([char]92) -ge 0 -or $Value.IndexOf([char]63) -ge 0 -or
        $Value.IndexOf([char]35) -ge 0 -or $Value.IndexOf([char]34) -ge 0 -or
        $Value.IndexOf([char]39) -ge 0) {
        throw "$Name 必须是以 / 开头的站内路径：$Value"
    }

    $prefix = if ($Value.EndsWith('/')) { $Value.Substring(0, $Value.Length - 1) } else { $Value }
    if (-not $prefix) { return '' }
    foreach ($segment in $prefix.Substring(1).Split('/')) {
        if (-not $segment -or $segment -eq '.' -or $segment -eq '..') {
            throw "$Name 含有空路径段或相对路径段：$Value"
        }
    }
    return $prefix
}

function Test-FrontendDist {
    param([string]$DistPath, [string]$PublicPath, [string]$ApiPrefix)

    $indexPath = Join-Path $DistPath 'index.html'
    $configPath = Join-Path $DistPath 'app.config.js'
    $rebuild = '请运行 build.bat 重新构建前端，不要使用 skipweb。'
    if (-not (Test-Path -LiteralPath $indexPath -PathType Leaf) -or
        -not (Test-Path -LiteralPath $configPath -PathType Leaf)) {
        throw "前端产物缺少 index.html 或 app.config.js。$rebuild"
    }

    # 检查浏览器实际读取的入口，避免旧前端与新服务端路由打进同一个可执行文件。
    $index = [IO.File]::ReadAllText($indexPath, [Text.Encoding]::UTF8)
    $scripts = [regex]::Matches($index, '<script\b[^>]*\ssrc\s*=\s*(?:"(?<src>[^"]*)"|''(?<src>[^'']*)''|(?<src>[^\s>]+))', 'IgnoreCase')
    $scriptPaths = foreach ($script in $scripts) { ($script.Groups['src'].Value -split '\?', 2)[0] }
    if ($scriptPaths -cnotcontains "$PublicPath/app.config.js") {
        throw "前端页面路径与 VITE_PUBLIC_PATH 不一致。$rebuild"
    }

    $config = [IO.File]::ReadAllText($configPath, [Text.Encoding]::UTF8)
    $payload = [regex]::Match($config, '\A\s*window\.[\w$]+\s*=\s*(?<json>\{.*\})\s*;\s*Object\.freeze\(', 'Singleline')
    if (-not $payload.Success) { throw "前端 app.config.js 格式无效。$rebuild" }
    $builtConfig = ConvertFrom-Json -InputObject $payload.Groups['json'].Value
    $builtPrefix = ConvertTo-RoutePrefix -Value $builtConfig.VITE_GLOB_API_URL_PREFIX -Name '前端产物中的 VITE_GLOB_API_URL_PREFIX'
    if ($builtPrefix -cne $ApiPrefix) {
        throw "前端 API 前缀与 VITE_GLOB_API_URL_PREFIX 不一致。$rebuild"
    }
}

function Set-YamlScalar {
    param(
        [System.Collections.Generic.List[string]]$Lines,
        [string]$TargetPath,
        [string]$Value,
        [switch]$AsBoolean,
        [string]$InsertAfter
    )

    if ($AsBoolean) {
        if ($Value -notin @('true', 'false')) { throw "$TargetPath 只接受 true 或 false" }
        $yamlValue = $Value.ToLowerInvariant()
    } else {
        $yamlValue = '"' + $Value + '"'
    }

    $sections = [System.Collections.Generic.List[object]]::new()
    $found = 0
    $insertIndex = -1
    $insertIndent = 0
    for ($i = 0; $i -lt $Lines.Count; $i++) {
        $line = $Lines[$i]
        $match = [regex]::Match($line, '^(?<indent> *)(?<key>[A-Za-z0-9_-]+):(?<tail>.*)$')
        if (-not $match.Success) { continue }

        $indent = $match.Groups['indent'].Value.Length
        $key = $match.Groups['key'].Value
        $tail = $match.Groups['tail'].Value
        while ($sections.Count -gt 0) {
            $last = $sections[$sections.Count - 1]
            if ($last.Indent -lt $indent) { break }
            $sections.RemoveAt($sections.Count - 1)
        }

        $parts = @($sections | ForEach-Object { $_.Key }) + $key
        $keyPath = $parts -join '.'
        if ($keyPath -eq $InsertAfter) {
            $insertIndex = $i + 1
            $insertIndent = $indent
        }
        if ($keyPath -eq $TargetPath) {
            $comment = [regex]::Match($tail, '\s+#.*$').Value
            $Lines[$i] = (' ' * $indent) + $key + ': ' + $yamlValue + $comment
            $found++
            continue
        }

        $trimmedTail = $tail.Trim()
        if (-not $trimmedTail -or $trimmedTail.StartsWith('#')) {
            [void]$sections.Add([pscustomobject]@{ Indent = $indent; Key = $key })
        }
    }

    if ($found -eq 0 -and $insertIndex -ge 0) {
        # 旧部署的配置可能没有该字段，按同级字段的缩进补齐，不重写其他配置。
        $key = ($TargetPath -split '\.')[-1]
        $Lines.Insert($insertIndex, (' ' * $insertIndent) + $key + ': ' + $yamlValue)
        return
    }
    if ($found -ne 1) { throw "配置中必须且只能找到一个字段：$TargetPath（找到 $found 个）" }
}

$publicPathValue = Read-EnvValue -EnvPath $FrontendEnvPath -Name 'VITE_PUBLIC_PATH'
$apiPrefixValue = Read-EnvValue -EnvPath $FrontendEnvPath -Name 'VITE_GLOB_API_URL_PREFIX'
$publicPath = ConvertTo-RoutePrefix -Value $publicPathValue -Name 'VITE_PUBLIC_PATH'
$apiPrefix = ConvertTo-RoutePrefix -Value $apiPrefixValue -Name 'VITE_GLOB_API_URL_PREFIX'
if ($FrontendDistPath) {
    Test-FrontendDist -DistPath $FrontendDistPath -PublicPath $publicPath -ApiPrefix $apiPrefix
}
if ($ValidateOnly) {
    Write-Output "生产入口配置校验通过：VITE_PUBLIC_PATH=$publicPath；VITE_GLOB_API_URL_PREFIX=$apiPrefix"
    exit 0
}
if (-not $Path -or -not (Test-Path -LiteralPath $Path -PathType Leaf)) {
    throw "找不到服务端配置文件：$Path"
}

$lines = [System.Collections.Generic.List[string]]::new()
foreach ($line in [IO.File]::ReadAllLines($Path, [Text.Encoding]::UTF8)) { [void]$lines.Add($line) }
Set-YamlScalar -Lines $lines -TargetPath 'system.mode' -Value 'product'
Set-YamlScalar -Lines $lines -TargetPath 'system.debug' -Value 'false' -AsBoolean
Set-YamlScalar -Lines $lines -TargetPath 'database.default.debug' -Value 'false' -AsBoolean
Set-YamlScalar -Lines $lines -TargetPath 'router.admin.prefix' -Value $apiPrefix
Set-YamlScalar -Lines $lines -TargetPath 'router.admin.publicPath' -Value ($publicPath + '/') -InsertAfter 'router.admin.prefix'
$websocketPrefix = if ($apiPrefix) { "$apiPrefix/socket" } else { '/socket' }
$openapiPath = if ($apiPrefix) { "$apiPrefix/api.json" } else { '/api.json' }
$swaggerPath = if ($apiPrefix) { "$apiPrefix/swagger" } else { '/swagger' }
Set-YamlScalar -Lines $lines -TargetPath 'router.websocket.prefix' -Value $websocketPrefix
Set-YamlScalar -Lines $lines -TargetPath 'router.websocket.sameOrigin' -Value 'true' -AsBoolean -InsertAfter 'router.websocket.prefix'
Set-YamlScalar -Lines $lines -TargetPath 'server.openapiPath' -Value $openapiPath
Set-YamlScalar -Lines $lines -TargetPath 'server.swaggerPath' -Value $swaggerPath
[IO.File]::WriteAllLines($Path, $lines.ToArray(), [Text.UTF8Encoding]::new($false))
Write-Output "后端生产路由已从 $FrontendEnvPath 读取：$apiPrefix"
