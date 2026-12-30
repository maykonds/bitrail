# BitRail v3 PowerShell Wrapper & @project Tab-Completion
# Preserves unquoted @project tokens before PowerShell splatting and provides Tab-completion.

if (Test-Path Alias:br) { Remove-Item Alias:br -Force -ErrorAction SilentlyContinue }
if (Test-Path Alias:bitrail) { Remove-Item Alias:bitrail -Force -ErrorAction SilentlyContinue }

function global:Invoke-BitRailCli {
    param(
        [System.Management.Automation.InvocationInfo]$CallerInvocation,
        [string[]]$FallbackArgs
    )
    $bitrailBin = if ($env:BITRAIL_BIN) { $env:BITRAIL_BIN } else { "__BITRAIL_BIN__" }
    $off = $CallerInvocation.OffsetInLine - 1
    if ($off -ge 0 -and $CallerInvocation.Line -and $CallerInvocation.Line.Length -gt $off) {
        $sub = $CallerInvocation.Line.Substring($off)
        $tokens = $null
        $errs = $null
        $ast = [System.Management.Automation.Language.Parser]::ParseInput($sub, [ref]$tokens, [ref]$errs)
        $cmdAst = $ast.Find({ param($n) $n -is [System.Management.Automation.Language.CommandAst] }, $false)
        if ($cmdAst) {
            $parsedArgs = @(foreach ($el in $cmdAst.CommandElements | Select-Object -Skip 1) {
                if ($el -is [System.Management.Automation.Language.VariableExpressionAst] -and $el.Splatted) {
                    '@' + $el.VariablePath.UserPath
                } elseif ($el -is [System.Management.Automation.Language.StringConstantExpressionAst]) {
                    $el.Value
                } elseif ($el -is [System.Management.Automation.Language.ExpandableStringExpressionAst]) {
                    $ExecutionContext.InvokeCommand.ExpandString($el.Value)
                } else {
                    $el.Extent.Text
                }
            })
            & $bitrailBin @parsedArgs
            return
        }
    }
    & $bitrailBin @FallbackArgs
}

function global:br {
    param([Parameter(ValueFromRemainingArguments = $true)][string[]]$Rest)
    Invoke-BitRailCli -CallerInvocation $MyInvocation -FallbackArgs $Rest
}

function global:bitrail {
    param([Parameter(ValueFromRemainingArguments = $true)][string[]]$Rest)
    Invoke-BitRailCli -CallerInvocation $MyInvocation -FallbackArgs $Rest
}

$bitrailCompleter = {
    param($commandName, $parameterName, $wordToComplete, $commandAst, $fakeBoundParameters)
    $bitrailBin = if ($env:BITRAIL_BIN) { $env:BITRAIL_BIN } else { "__BITRAIL_BIN__" }
    $items = & $bitrailBin complete $wordToComplete 2>$null
    foreach ($it in $items) {
        $val = "$it".Trim()
        if ($val) {
            [System.Management.Automation.CompletionResult]::new($val, $val, 'ParameterValue', $val)
        }
    }
}

Register-ArgumentCompleter -CommandName br -ParameterName Rest -ScriptBlock $bitrailCompleter
Register-ArgumentCompleter -CommandName bitrail -ParameterName Rest -ScriptBlock $bitrailCompleter
