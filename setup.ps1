<#
.SYNOPSIS
    BitRail v2 (Agent-Native Kit) Auto-Setup for Claude Code, Antigravity (agy), and OpenAI Codex.

.EXAMPLE
    .\setup.ps1                  # Global copy install for all detected CLIs
    .\setup.ps1 -Link            # Global live-link install (NTFS junctions, zero admin required)
    .\setup.ps1 -Doctor          # Diagnose detected CLIs and installed br-* skills
    .\setup.ps1 -Project D:\app  # Bootstrap team repo (.agents/skills, .claude/, AGENTS.md, .bitrail/)
    .\setup.ps1 -Uninstall       # Cleanly remove all br-* skills and bitrail-critic subagent
#>
[CmdletBinding()]
param(
    [switch]$Link,
    [string]$Project = "",
    [switch]$MemoryOnly,
    [string[]]$Agents = @(),
    [switch]$Force,
    [switch]$Uninstall,
    [switch]$Doctor
)

$ErrorActionPreference = "Stop"

$KitRoot = Split-Path -Parent $MyInvocation.MyCommand.Definition
$SkillsSourceDir = Join-Path $KitRoot "skills"
$ClaudeCriticSource = Join-Path $KitRoot "agents\claude\bitrail-critic.md"
$SkeletonDir = Join-Path $KitRoot "templates\repo-skeleton"

$SkillNames = @("br-init", "br-impact", "br-spec", "br-critic", "br-ship")

$UserHome = $HOME
if (-not $UserHome) { $UserHome = $env:USERPROFILE }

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

function Test-ToolAvailable([string]$Name) {
    return $null -ne (Get-Command $Name -ErrorAction SilentlyContinue)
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
    Write-Host "=== BitRail v2 Doctor ===" -ForegroundColor Cyan
    foreach ($tool in @("git", "python", "claude", "agy", "codex")) {
        $cmd = Get-Command $tool -ErrorAction SilentlyContinue
        $status = if ($cmd) { "FOUND ($($cmd.Source))" } else { "NOT FOUND" }
        Write-Host ("  Tool {0,-8}: {1}" -f $tool, $status)
    }
    Write-Host ""
    foreach ($key in $Targets.Keys) {
        $t = $Targets[$key]
        Write-Host "[$key] ($($t.SkillsDir))" -ForegroundColor Yellow
        foreach ($sk in $SkillNames) {
            $p = Join-Path $t.SkillsDir $sk
            $skillMd = Join-Path $p "SKILL.md"
            if (Test-Path -LiteralPath $skillMd) {
                $mode = if (Test-IsReparsePoint $p) { "INSTALLED (LINK)" } else { "INSTALLED (COPY)" }
                Write-Host ("  - {0,-12}: {1}" -f $sk, $mode) -ForegroundColor Green
            } else {
                Write-Host ("  - {0,-12}: NOT INSTALLED" -f $sk) -ForegroundColor DarkGray
            }
        }
        if ($t.AgentsDir) {
            $criticPath = Join-Path $t.AgentsDir "bitrail-critic.md"
            $cState = if (Test-Path -LiteralPath $criticPath) { "INSTALLED" } else { "NOT INSTALLED" }
            Write-Host ("  - {0,-12}: {1}" -f "critic-agent", $cState)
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
        Remove-SafeTarget (Join-Path $ProjRoot ".claude\agents\bitrail-critic.md")
        Write-Host "Done. Repository memory (.bitrail/ and AGENTS.md) was preserved." -ForegroundColor Green
        exit 0
    }

    Write-Host "Bootstrapping BitRail in project: $ProjRoot" -ForegroundColor Cyan
    if (-not $MemoryOnly) {
        foreach ($sk in $SkillNames) {
            $src = Join-Path $SkillsSourceDir $sk
            $m1 = Install-Directory -Source $src -Destination (Join-Path $ProjRoot ".agents\skills\$sk") -UseLink ([bool]$Link)
            $m2 = Install-Directory -Source $src -Destination (Join-Path $ProjRoot ".claude\skills\$sk") -UseLink ([bool]$Link)
            Write-Host ("  [skill] {0,-10} -> .agents/skills & .claude/skills ({1})" -f $sk, $m1) -ForegroundColor Green
        }
        $projClaudeAgents = Join-Path $ProjRoot ".claude\agents"
        if (-not (Test-Path -LiteralPath $projClaudeAgents)) {
            New-Item -ItemType Directory -Path $projClaudeAgents -Force | Out-Null
        }
        Copy-Item -LiteralPath $ClaudeCriticSource -Destination (Join-Path $projClaudeAgents "bitrail-critic.md") -Force
        Write-Host "  [agent] bitrail-critic -> .claude/agents/bitrail-critic.md" -ForegroundColor Green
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
    Write-Host "`nNext step: open claude, agy, or codex in '$ProjRoot' and run /br-init (or 'use br-init')." -ForegroundColor Cyan
    exit 0
}

# Global User Mode
$SelectedAgents = Resolve-SelectedAgents $Agents
if ($SelectedAgents.Count -eq 0) {
    Write-Warning "No supported CLIs (claude, agy, codex) detected. Pass -Agents claude,agy,codex to force install."
    exit 1
}

if ($Uninstall) {
    Write-Host "Uninstalling global BitRail (br-*) skills..." -ForegroundColor Cyan
    foreach ($ag in $SelectedAgents) {
        $t = $Targets[$ag]
        foreach ($sk in $SkillNames) {
            Remove-SafeTarget (Join-Path $t.SkillsDir $sk)
        }
        if ($t.AgentsDir) {
            Remove-SafeTarget (Join-Path $t.AgentsDir "bitrail-critic.md")
        }
        Write-Host "  [$ag] removed br-* skills from $($t.SkillsDir)" -ForegroundColor Green
    }
    exit 0
}

Write-Host "Installing BitRail v2 globally for: $($SelectedAgents -join ', ')" -ForegroundColor Cyan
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
        $criticDst = Join-Path $t.AgentsDir "bitrail-critic.md"
        Remove-SafeTarget $criticDst
        Copy-Item -LiteralPath $ClaudeCriticSource -Destination $criticDst -Force
        Write-Host ("  [{0,-6}] {1,-10} -> {2} (COPY)" -f $ag, "critic", $criticDst) -ForegroundColor Green
    }
}
Write-Host "`nBitRail v2 ready! Available skills: br-init, br-impact, br-spec, br-critic, br-ship" -ForegroundColor Cyan
