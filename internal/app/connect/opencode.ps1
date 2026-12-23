# Connects OpenCode to a Camarades gateway, or disconnects it.
#   & ([scriptblock]::Create((irm https://GATEWAY/connect/opencode.ps1))) https://GATEWAY CODE
#   & ([scriptblock]::Create((irm https://GATEWAY/connect/opencode.ps1))) remove
# It adds the gateway to the user's OpenCode configuration, keeps everything
# else in the file, saves a copy first and stores the key in a private file.
param([string]$Origin, [string]$Code)
$ErrorActionPreference = 'Stop'

# Read-Config splits JSONC into tokens with positions and finds the gateway in a
# section. OpenCode 1 keeps providers in "provider", OpenCode 2 in "providers".
function Read-Config([string]$Text, [string]$Section) {
    $pattern = '"(?:[^"\\\r\n]|\\.)*"|//[^\r\n]*|/\*[\s\S]*?\*/|[{}\[\],:]|[^\s{}\[\],:"/]+'
    $tokens = New-Object System.Collections.ArrayList
    $end = 0
    foreach ($m in [regex]::Matches($Text, $pattern)) {
        if ($Text.Substring($end, $m.Index - $end).Trim() -ne '') { return $null }
        $end = $m.Index + $m.Length
        if (-not ($m.Value.StartsWith('//') -or $m.Value.StartsWith('/*'))) { [void]$tokens.Add($m) }
    }
    if ($Text.Substring($end).Trim() -ne '') { return $null }
    $found = @{ Section = $Section; Tokens = $tokens; Open = -1; Entry = -1; Last = -1 }
    if ($tokens.Count -eq 0) { return $found }
    if ($tokens[0].Value -cne '{') { return $null }
    $value = { param($n) if ($n -lt $tokens.Count) { $tokens[$n].Value } else { '' } }
    $stack = New-Object System.Collections.ArrayList
    $inside = $false
    for ($i = 0; $i -lt $tokens.Count; $i++) {
        $t = $tokens[$i].Value
        $depth = $stack.Count
        if ($depth -eq 0 -and $i -gt 0) { return $null }
        if ($t -ceq '{' -or $t -ceq '[') { [void]$stack.Add($t); continue }
        if ($t -ceq '}' -or $t -ceq ']') {
            $start = if ($t -ceq '}') { '{' } else { '[' }
            if ($stack[$depth - 1] -cne $start) { return $null }
            $stack.RemoveAt($depth - 1)
            if ($depth -eq 2) { $inside = $false }
            if ($found.Entry -ge 0 -and $found.Last -lt 0 -and $depth -eq 3) { $found.Last = $i }
            continue
        }
        if ($depth -gt 2 -or $stack[$depth - 1] -cne '{' -or (& $value ($i + 1)) -cne ':') { continue }
        $next = & $value ($i + 2)
        if ($depth -eq 1 -and $t -ceq "`"$Section`"") {
            if ($found.Open -ge 0 -or $next -cne '{') { return $null }
            $found.Open = $i + 2
            $inside = $true
        }
        if ($depth -eq 2 -and $inside -and $t -ceq '"camarades"') {
            if ($found.Entry -ge 0) { return $null }
            $found.Entry = $i
            if ($next -cne '{' -and $next -cne '[') { $found.Last = $i + 2 }
        }
    }
    if ($stack.Count -ne 0) { return $null }
    return $found
}

function Add-Entry([string]$Text, $Config, [string]$Block) {
    $nl = if ($Text.Contains("`r`n")) { "`r`n" } else { "`n" }
    $tokens = $Config.Tokens
    if ($tokens.Count -eq 0) {
        return (@('{', '  "$schema": "https://opencode.ai/config.json",', "  `"$($Config.Section)`": {", "    `"camarades`": $Block", '  }', '}', '') -join $nl)
    }
    if ($Config.Entry -ge 0) {
        $from = $tokens[$Config.Entry + 2].Index
        $to = $tokens[$Config.Last].Index + $tokens[$Config.Last].Length
        return $Text.Substring(0, $from) + $Block + $Text.Substring($to)
    }
    if ($Config.Open -ge 0) {
        $at = $tokens[$Config.Open].Index + 1
        $tail = if ($tokens[$Config.Open + 1].Value -ceq '}') { "$nl  " } else { ',' }
        return $Text.Substring(0, $at) + "$nl    `"camarades`": $Block$tail" + $Text.Substring($at)
    }
    $at = $tokens[0].Index + 1
    $tail = if ($tokens[1].Value -ceq '}') { $nl } else { ',' }
    return $Text.Substring(0, $at) + "$nl  `"$($Config.Section)`": {$nl    `"camarades`": $Block$nl  }$tail" + $Text.Substring($at)
}

function Remove-Entry([string]$Text, $Config) {
    $tokens = $Config.Tokens
    $head = $Text.Substring(0, $tokens[$Config.Entry].Index)
    $last = $tokens[$Config.Last]
    $to = $last.Index + $last.Length
    if ($tokens[$Config.Last + 1].Value -ceq ',') {
        $to = $tokens[$Config.Last + 1].Index + 1
    } elseif ($tokens[$Config.Entry - 1].Value -ceq ',') {
        $head = $head.Remove($tokens[$Config.Entry - 1].Index, 1)
    }
    return ($head -replace '\r?\n?[ \t]*\z', '') + $Text.Substring($to)
}

function Save-Config([string]$Path, [string]$Old, [string]$New) {
    $bom = $false
    if (Test-Path -LiteralPath $Path) {
        if ($Old -ceq $New) { return }
        $copy = "$Path.camarades-backup-$(Get-Date -Format yyyyMMdd-HHmmss)"
        Copy-Item -LiteralPath $Path -Destination $copy
        Write-Host "Previous configuration: $copy"
        $bytes = [IO.File]::ReadAllBytes($Path)
        $bom = $bytes.Length -ge 3 -and $bytes[0] -eq 0xEF -and $bytes[1] -eq 0xBB -and $bytes[2] -eq 0xBF
    }
    [IO.File]::WriteAllText($Path, $New, (New-Object Text.UTF8Encoding $bom))
}

# The key file is readable by the current user only, before the key is in it.
function Save-Key([string]$Path, [string]$Key) {
    if (Test-Path -LiteralPath $Path) { Remove-Item -LiteralPath $Path -Force }
    [IO.File]::WriteAllText($Path, '')
    if ($env:OS -eq 'Windows_NT') {
        $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
        & "$env:SystemRoot\System32\icacls.exe" $Path /inheritance:r /grant:r "*${sid}:F" | Out-Null
        if ($LASTEXITCODE -ne 0) { throw "Cannot protect $Path. Nothing was changed." }
    } else {
        chmod 600 $Path
    }
    [IO.File]::WriteAllText($Path, $Key)
}

$user = if ($env:OS -eq 'Windows_NT') { $env:USERPROFILE } else { $env:HOME }
$base = if ($env:XDG_CONFIG_HOME) { $env:XDG_CONFIG_HOME } else { Join-Path $user '.config' }
$dir = Join-Path $base 'opencode'
$secretDir = Join-Path (Join-Path $user '.config') 'camarades'
$secret = Join-Path $secretDir 'opencode.key'
$remove = $Origin -eq 'remove'
if (-not $Origin -or (-not $remove -and -not $Code)) { throw 'Copy the whole command from the Camarades panel.' }

# The file that already has the gateway, else the one OpenCode reads last.
$sections = 'provider', 'providers'
$file = $null; $text = ''; $found = $false
foreach ($name in 'opencode.jsonc', 'opencode.json', 'config.json') {
    $path = Join-Path $dir $name
    if (-not (Test-Path -LiteralPath $path)) { continue }
    $candidate = [IO.File]::ReadAllText($path)
    foreach ($section in $sections) {
        $parsed = Read-Config $candidate $section
        if (-not $parsed) { throw "Cannot read $path as an OpenCode configuration. Nothing was changed. Fix the file or use the manual setup in the panel." }
        if ($parsed.Entry -ge 0) { $found = $true }
    }
    if (-not $file -or $found) { $file = $path; $text = $candidate }
    if ($found) { break }
}
if (-not $file) { $file = Join-Path $dir 'opencode.json' }
$new = $text

if ($remove) {
    foreach ($section in $sections) {
        $config = Read-Config $new $section
        if ($config.Entry -ge 0) { $new = Remove-Entry $new $config }
    }
    if ($found) { Save-Config $file $text $new }
    if (Test-Path -LiteralPath $secret) { Remove-Item -LiteralPath $secret -Force }
    Write-Host 'Camarades is disconnected from OpenCode.'
    return
}

try {
    $answer = Invoke-RestMethod -Method Post -Uri "$Origin/connect/exchange" -Body $Code -ContentType 'text/plain' -UseBasicParsing
} catch {
    if ($_.Exception.Response) { throw 'The setup code has expired or was already used. Create a new command in the panel.' }
    throw "Cannot reach ${Origin}: $($_.Exception.Message)"
}
$key, $blocks = ([string]$answer).Trim() -split "`n"
if ($key -notlike 'sk-cm-*' -or @($blocks).Count -ne 2) { throw "Unexpected answer from $Origin. Nothing was changed." }

for ($n = 0; $n -lt 2; $n++) { $new = Add-Entry $new (Read-Config $new $sections[$n]) $blocks[$n] }
[void][IO.Directory]::CreateDirectory($dir)
[void][IO.Directory]::CreateDirectory($secretDir)
Save-Key $secret $key
Save-Config $file $text $new

Write-Host "OpenCode is connected to $Origin" -ForegroundColor Green
Write-Host "Configuration: $file"
if ($new -match '"(enabled|disabled)_providers"') { Write-Host 'Note: this file limits providers. Make sure "camarades" is allowed.' }
if (Get-Command opencode -ErrorAction SilentlyContinue) {
    Write-Host 'Start opencode and choose a model with /models. Restart it if it is running.'
} else {
    Write-Host 'OpenCode is not installed yet: https://opencode.ai/docs'
}
