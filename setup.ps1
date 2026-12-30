<#
.SYNOPSIS
    BitRail v3 Auto-Setup: Go Control Plane binary (`bitrail` / `br`), Skills (br-*), and Dual-Model Subagents.

.EXAMPLE
    .\setup.ps1                  # Global copy install (skills + subagents + `bitrail`/`br` CLI)
    .\setup.ps1 -Link            # Global live-link install (NTFS junctions, zero admin required)
    .\setup.ps1 -Doctor          # Diagnose CLIs, `bitrail`/`br` binary, and installed br-* skills
    .\setup.ps1 -Project D:\app  # Bootstrap team repo (.agents/skills, .claude/, AGENTS.md, .bitrail/)
    .\setup.ps1 -Uninstall       # Cleanly remove br-* skills, subagents, `bitrail`/`br` binary, and profile hook
#>
[CmdletBinding()]
param(
    [switch]$Link,
    [string]$Project = "",
    [switch]$MemoryOnly,
    [string[]]$Agents = @(),
    [switch]$NoProfileHook,
    [switch]$Force,
    [switch]$Uninstall,
    [switch]$Doctor
)

$ErrorActionPreference = "Stop"

$KitRoot = Split-Path -Parent $MyInvocation.MyCommand.Definition
$SkillsSourceDir = Join-Path $KitRoot "skills"
$ClaudeAgentsSourceDir = Join-Path $KitRoot "agents\claude"
$SkeletonDir = Join-Path $KitRoot "templates\repo-skeleton"
$ProfileTemplatePath = Join-Path $KitRoot "cli\shims\bitrail-profile.ps1"

$SkillNames = @("br-init", "br-impact", "br-spec", "br-critic", "br-ship", "br-specialize")
$ClaudeSubagents = @("bitrail-architect.md", "bitrail-critic.md")

$UserHome = $HOME
if (-not $UserHome) { $UserHome = $env:USERPROFILE }

$LocalBinDir = Join-Path $UserHome ".local\bin"
$BitrailExePath = Join-Path $LocalBinDir "bitrail.exe"
$BitrailConfigDir = Join-Path $UserHome ".config\bitrail"
$InstalledProfileScript = Join-Path $BitrailConfigDir "profile.ps1"

$CodexHome = if ($env:CODEX_HOME) { $env:CODEX_HOME } else { Join-Path $UserHome ".codex" }
$Targets = [ordered]@{
    claude = @{
        Binary    = "claude"
        ConfigDir = Join-Path $UserHome ".claude"
        SkillsDir = Join-Path $UserHome ".claude\skills"
        AgentsDir = Join-Path $UserHome ".claude\agents"
    }
    agy    = @{
        Binary    = "agy"
        ConfigDir = Join-Path $UserHome ".gemini"
        SkillsDir = Join-Path $UserHome ".gemini\config\skills"
        AgentsDir = ""
    }
    codex  = @{
        Binary    = "codex"
        ConfigDir = $CodexHome
        SkillsDir = Join-Path $CodexHome "skills"
        AgentsDir = ""
    }
}

function Get-CommandSafe([string]$Name) {
    try {
        return (Get-Command $Name -ErrorAction SilentlyContinue | Select-Object -First 1)
    } catch {
        return $null
    }
}

function Test-ToolAvailable([string]$Name) {
    return $null -ne (Get-CommandSafe $Name)
}

function Test-IsReparsePoint([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return $false }
    $item = Get-Item -LiteralPath $Path -Force
    return [bool]($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint)
}

function Remove-SafeTarget([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return }
    if (Test-IsReparsePoint $Path) {
        $item = Get-Item -LiteralPath $Path -Force
        if ($item.PSIsContainer) {
            [System.IO.Directory]::Delete($Path, $false)
        } else {
            [System.IO.File]::Delete($Path)
        }
    } else {
        Remove-Item -LiteralPath $Path -Recurse -Force
    }
}

function Install-Directory([string]$Source, [string]$Destination, [bool]$UseLink) {
    $parent = Split-Path -Parent $Destination
    if (-not (Test-Path -LiteralPath $parent)) {
        New-Item -ItemType Directory -Path $parent -Force | Out-Null
    }
    Remove-SafeTarget $Destination

    if ($UseLink) {
        try {
            New-Item -ItemType Junction -Path $Destination -Target $Source | Out-Null
            return "LINK"
        } catch {
            Copy-Item -LiteralPath $Source -Destination $Destination -Recurse -Force
            return "COPY (link fallback)"
        }
    } else {
        Copy-Item -LiteralPath $Source -Destination $Destination -Recurse -Force
        return "COPY"
    }
}

function Get-PowerShellProfileCandidates {
    $candidates = @()
    if ($PROFILE) { $candidates += $PROFILE }
    $docs = [Environment]::GetFolderPath("MyDocuments")
    if ($docs) {
        $candidates += (Join-Path $docs "WindowsPowerShell\Microsoft.PowerShell_profile.ps1")
        $candidates += (Join-Path $docs "PowerShell\Microsoft.PowerShell_profile.ps1")
    }
    return ($candidates | Where-Object { $_ } | Select-Object -Unique)
}

function Install-BrLauncher {
    if (-not (Test-ToolAvailable "go")) {
        throw "Go toolchain ('go') is required to build BitRail v3 (cmd/bitrail). Install Go 1.24+ and re-run setup.ps1."
    }
    if (-not (Test-Path -LiteralPath $LocalBinDir)) {
        New-Item -ItemType Directory -Path $LocalBinDir -Force | Out-Null
    }
    if (-not (Test-Path -LiteralPath $BitrailConfigDir)) {
        New-Item -ItemType Directory -Path $BitrailConfigDir -Force | Out-Null
    }

    # 1. Build BitRail v3 Go binary into ~/.local/bin/bitrail.exe
    $tmpExePath = "$BitrailExePath.new"
    Push-Location $KitRoot
    try {
        & go build -o $tmpExePath ./cmd/bitrail
        if ($LASTEXITCODE -ne 0) {
            throw "go build ./cmd/bitrail failed with exit code $LASTEXITCODE"
        }
    } finally {
        Pop-Location
    }
    Move-Item -LiteralPath $tmpExePath -Destination $BitrailExePath -Force
    Write-Host "  [cli   ] bitrail   -> $BitrailExePath" -ForegroundColor Green

    # Remove stale br.exe if an older v1 Go binary exists here so shims stay consistent
    Remove-SafeTarget (Join-Path $LocalBinDir "br.exe")

    # 2. Windows CMD shim (br.cmd) & Git Bash shim (br) pointing to bitrail.exe
    $brCmdPath = Join-Path $LocalBinDir "br.cmd"
    $cmdContent = "@echo off`r`n`"%~dp0bitrail.exe`" %*`r`n"
    [System.IO.File]::WriteAllText($brCmdPath, $cmdContent, [System.Text.UTF8Encoding]::new($false))

    $brShPath = Join-Path $LocalBinDir "br"
    $unixBitrailExe = $BitrailExePath -replace "\\", "/"
    $shContent = "#!/usr/bin/env bash`nexec `"$unixBitrailExe`" `"`$@`"`n"
    [System.IO.File]::WriteAllText($brShPath, $shContent, [System.Text.UTF8Encoding]::new($false))

    # Ensure ~/.local/bin is in User PATH
    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if (-not $userPath) { $userPath = "" }
    $parts = $userPath -split ";" | Where-Object { $_ }
    $normTarget = $LocalBinDir.TrimEnd("\").ToLowerInvariant()
    $inPath = $false
    foreach ($p in $parts) {
        if ($p.TrimEnd("\").ToLowerInvariant() -eq $normTarget) { $inPath = $true; break }
    }
    if (-not $inPath) {
        $newPath = if ($userPath) { "$userPath;$LocalBinDir" } else { $LocalBinDir }
        [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        $env:PATH = "$env:PATH;$LocalBinDir"
        Write-Host "  [path  ] added $LocalBinDir to User PATH" -ForegroundColor Green
    }
    Write-Host "  [cli   ] br        -> $brCmdPath" -ForegroundColor Green

    # 3. PowerShell AST wrapper & @project Tab-Completer
    $tpl = [System.IO.File]::ReadAllText($ProfileTemplatePath, [System.Text.Encoding]::UTF8)
    $rendered = $tpl.Replace("__BITRAIL_BIN__", $BitrailExePath)
    [System.IO.File]::WriteAllText($InstalledProfileScript, $rendered, [System.Text.UTF8Encoding]::new($false))

    if (-not $NoProfileHook) {
        $hookBlock = "# >>> bitrail >>>`r`nif (Test-Path `"$InstalledProfileScript`") { . `"$InstalledProfileScript`" }`r`n# <<< bitrail <<<"
        foreach ($profPath in (Get-PowerShellProfileCandidates)) {
            $profDir = Split-Path -Parent $profPath
            if (($profPath -ne $PROFILE) -and (-not (Test-Path -LiteralPath $profPath)) -and (-not (Test-Path -LiteralPath $profDir))) {
                continue
            }
            if (-not (Test-Path -LiteralPath $profDir)) {
                New-Item -ItemType Directory -Path $profDir -Force | Out-Null
            }
            $existing = if (Test-Path -LiteralPath $profPath) {
                [System.IO.File]::ReadAllText($profPath, [System.Text.Encoding]::UTF8)
            } else { "" }

            $pattern = "(?s)# >>> bitrail >>>.*?# <<< bitrail <<<"
            if ($existing -match $pattern) {
                $updated = [regex]::Replace($existing, $pattern, $hookBlock)
            } else {
                $sep = if ($existing -and (-not $existing.EndsWith("`n"))) { "`r`n`r`n" } elseif ($existing) { "`r`n" } else { "" }
                $updated = $existing + $sep + $hookBlock + "`r`n"
            }
            if ($updated -ne $existing) {
                [System.IO.File]::WriteAllText($profPath, $updated, [System.Text.UTF8Encoding]::new($false))
            }
            Write-Host "  [shell ] hooked @project AST + Tab-complete in $profPath" -ForegroundColor Green
        }
        # Refresh global:br / global:bitrail immediately in the current PowerShell session
        . $InstalledProfileScript
    }
}

function Uninstall-BrLauncher {
    Remove-SafeTarget $BitrailExePath
    Remove-SafeTarget (Join-Path $LocalBinDir "br.exe")
    Remove-SafeTarget (Join-Path $LocalBinDir "br.cmd")
    Remove-SafeTarget (Join-Path $LocalBinDir "br")
    Remove-SafeTarget $InstalledProfileScript

    $pattern = "(?s)\r?\n?# >>> bitrail >>>.*?# <<< bitrail <<<\r?\n?"
    foreach ($profPath in (Get-PowerShellProfileCandidates)) {
        if (Test-Path -LiteralPath $profPath) {
            $existing = [System.IO.File]::ReadAllText($profPath, [System.Text.Encoding]::UTF8)
            if ($existing -match "# >>> bitrail >>>") {
                $cleaned = [regex]::Replace($existing, $pattern, "`r`n").TrimEnd() + "`r`n"
                [System.IO.File]::WriteAllText($profPath, $cleaned, [System.Text.UTF8Encoding]::new($false))
                Write-Host "  [shell ] removed BitRail hook from $profPath" -ForegroundColor Green
            }
        }
    }
}

function Resolve-SelectedAgents([string[]]$Requested) {
    $parsed = @()
    foreach ($entry in $Requested) {
        foreach ($part in ($entry -split ",")) {
            $clean = $part.Trim().ToLowerInvariant()
            if ($clean) { $parsed += $clean }
        }
    }
    if ($parsed.Count -gt 0) {
        foreach ($a in $parsed) {
            if (-not $Targets.Contains($a)) {
                throw "Unknown agent '$a'. Supported: claude, agy, codex"
            }
        }
        return $parsed
    }

    $detected = @()
    foreach ($key in $Targets.Keys) {
        $t = $Targets[$key]
        if ((Test-ToolAvailable $t.Binary) -or (Test-Path -LiteralPath $t.ConfigDir)) {
            $detected += $key
        }
    }
    return $detected
}

if ($Doctor) {
    Write-Host "=== BitRail v3 Doctor ===" -ForegroundColor Cyan
    foreach ($tool in @("git", "go", "python", "bitrail", "br", "claude", "agy", "codex")) {
        $cmd = Get-CommandSafe $tool
        if ($cmd) {
            $detail = if ($cmd.Source) { "$($cmd.CommandType): $($cmd.Source)" } else { "$($cmd.CommandType)" }
            $status = "FOUND ($detail)"
        } else {
            $status = "NOT FOUND"
        }
        Write-Host ("  Tool {0,-8}: {1}" -f $tool, $status)
    }
    $binState = if (Test-Path -LiteralPath $BitrailExePath) { "INSTALLED ($BitrailExePath)" } else { "NOT BUILT (run .\setup.ps1)" }
    Write-Host ("  v3 Binary    : {0}" -f $binState)
    $profState = if (Test-Path -LiteralPath $InstalledProfileScript) { "INSTALLED ($InstalledProfileScript)" } else { "NOT INSTALLED" }
    Write-Host ("  PS Hook      : {0}" -f $profState)
    Write-Host ""
    foreach ($key in $Targets.Keys) {
        $t = $Targets[$key]
        Write-Host "[$key] ($($t.SkillsDir))" -ForegroundColor Yellow
        foreach ($sk in $SkillNames) {
            $p = Join-Path $t.SkillsDir $sk
            $skillMd = Join-Path $p "SKILL.md"
            if (Test-Path -LiteralPath $skillMd) {
                $mode = if (Test-IsReparsePoint $p) { "INSTALLED (LINK)" } else { "INSTALLED (COPY)" }
                Write-Host ("  - {0,-16}: {1}" -f $sk, $mode) -ForegroundColor Green
            } else {
                Write-Host ("  - {0,-16}: NOT INSTALLED" -f $sk) -ForegroundColor DarkGray
            }
        }
        if ($t.AgentsDir) {
            foreach ($sub in $ClaudeSubagents) {
                $subPath = Join-Path $t.AgentsDir $sub
                $sState = if (Test-Path -LiteralPath $subPath) { "INSTALLED" } else { "NOT INSTALLED" }
                Write-Host ("  - {0,-16}: {1}" -f ($sub -replace '\.md$',''), $sState)
            }
        }
    }
    exit 0
}

# Project / Team Repository Mode
if ($Project) {
    $ProjRoot = [System.IO.Path]::GetFullPath($Project)
    if (-not (Test-Path -LiteralPath $ProjRoot)) {
        New-Item -ItemType Directory -Path $ProjRoot -Force | Out-Null
    }

    if ($Uninstall) {
        Write-Host "Uninstalling BitRail skills from project: $ProjRoot" -ForegroundColor Cyan
        foreach ($sk in $SkillNames) {
            Remove-SafeTarget (Join-Path $ProjRoot ".agents\skills\$sk")
            Remove-SafeTarget (Join-Path $ProjRoot ".claude\skills\$sk")
        }
        foreach ($sub in $ClaudeSubagents) {
            Remove-SafeTarget (Join-Path $ProjRoot ".claude\agents\$sub")
        }
        Write-Host "Done. Repository memory (.bitrail/ and AGENTS.md) was preserved." -ForegroundColor Green
        exit 0
    }

    Write-Host "Bootstrapping BitRail in project: $ProjRoot" -ForegroundColor Cyan
    if (-not $MemoryOnly) {
        foreach ($sk in $SkillNames) {
            $src = Join-Path $SkillsSourceDir $sk
            $m1 = Install-Directory -Source $src -Destination (Join-Path $ProjRoot ".agents\skills\$sk") -UseLink ([bool]$Link)
            Install-Directory -Source $src -Destination (Join-Path $ProjRoot ".claude\skills\$sk") -UseLink ([bool]$Link) | Out-Null
            Write-Host ("  [skill] {0,-10} -> .agents/skills & .claude/skills ({1})" -f $sk, $m1) -ForegroundColor Green
        }
        $projClaudeAgents = Join-Path $ProjRoot ".claude\agents"
        if (-not (Test-Path -LiteralPath $projClaudeAgents)) {
            New-Item -ItemType Directory -Path $projClaudeAgents -Force | Out-Null
        }
        foreach ($sub in $ClaudeSubagents) {
            Copy-Item -LiteralPath (Join-Path $ClaudeAgentsSourceDir $sub) -Destination (Join-Path $projClaudeAgents $sub) -Force
            Write-Host "  [agent] $sub -> .claude/agents/$sub" -ForegroundColor Green
        }
    }

    $skeletonFiles = @(
        "AGENTS.md",
        "CLAUDE.md",
        ".bitrail\context.md",
        ".bitrail\rules.md",
        ".bitrail\decisions.md",
        ".bitrail\areas\.gitkeep"
    )
    foreach ($rel in $skeletonFiles) {
        $srcFile = Join-Path $SkeletonDir $rel
        $dstFile = Join-Path $ProjRoot $rel
        $dstDir = Split-Path -Parent $dstFile
        if (-not (Test-Path -LiteralPath $dstDir)) {
            New-Item -ItemType Directory -Path $dstDir -Force | Out-Null
        }
        if ((-not (Test-Path -LiteralPath $dstFile)) -or $Force) {
            Copy-Item -LiteralPath $srcFile -Destination $dstFile -Force
            Write-Host "  [memory] created $rel" -ForegroundColor Green
        } else {
            Write-Host "  [memory] kept existing $rel" -ForegroundColor DarkGray
        }
    }
    Write-Host "`nNext step: run 'br add $(Split-Path -Leaf $ProjRoot) `"$ProjRoot`"' or open your CLI and run /br-init." -ForegroundColor Cyan
    exit 0
}

# Global User Mode
$SelectedAgents = Resolve-SelectedAgents $Agents
if ($SelectedAgents.Count -eq 0) {
    Write-Warning "No supported CLIs (claude, agy, codex) detected. Pass -Agents claude,agy,codex to force install."
    exit 1
}

if ($Uninstall) {
    Write-Host "Uninstalling global BitRail (br-* skills, subagents, and br CLI)..." -ForegroundColor Cyan
    foreach ($ag in $SelectedAgents) {
        $t = $Targets[$ag]
        foreach ($sk in $SkillNames) {
            Remove-SafeTarget (Join-Path $t.SkillsDir $sk)
        }
        if ($t.AgentsDir) {
            foreach ($sub in $ClaudeSubagents) {
                Remove-SafeTarget (Join-Path $t.AgentsDir $sub)
            }
        }
        Write-Host "  [$ag] removed br-* skills from $($t.SkillsDir)" -ForegroundColor Green
    }
    Uninstall-BrLauncher
    Write-Host "  [cli ] removed br launcher shim (config preserved in ~/.config/bitrail/config.json)" -ForegroundColor Green
    exit 0
}

Write-Host "Installing BitRail v3 globally for: $($SelectedAgents -join ', ')" -ForegroundColor Cyan
foreach ($ag in $SelectedAgents) {
    $t = $Targets[$ag]
    foreach ($sk in $SkillNames) {
        $src = Join-Path $SkillsSourceDir $sk
        $dst = Join-Path $t.SkillsDir $sk
        $mode = Install-Directory -Source $src -Destination $dst -UseLink ([bool]$Link)
        Write-Host ("  [{0,-6}] {1,-10} -> {2} ({3})" -f $ag, $sk, $dst, $mode) -ForegroundColor Green
    }
    if ($t.AgentsDir) {
        if (-not (Test-Path -LiteralPath $t.AgentsDir)) {
            New-Item -ItemType Directory -Path $t.AgentsDir -Force | Out-Null
        }
        foreach ($sub in $ClaudeSubagents) {
            $subDst = Join-Path $t.AgentsDir $sub
            Remove-SafeTarget $subDst
            Copy-Item -LiteralPath (Join-Path $ClaudeAgentsSourceDir $sub) -Destination $subDst -Force
            Write-Host ("  [{0,-6}] {1,-10} -> {2} (COPY)" -f $ag, ($sub -replace 'bitrail-|\.md',''), $subDst) -ForegroundColor Green
        }
    }
}
Install-BrLauncher
Write-Host "`nBitRail v3 ready! Run 'br' (Cockpit TUI), 'br ui' (Web UI), or 'br --help'." -ForegroundColor Cyan
