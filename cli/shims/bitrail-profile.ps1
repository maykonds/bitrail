# BitRail PowerShell Wrapper & @project Tab-Completion
# Preserves unquoted @project tokens before PowerShell splatting and provides Tab-completion.

function global:br {
    param([Parameter(ValueFromRemainingArguments = $true)][string[]]$Rest)
    $brScript = if ($env:BITRAIL_BR_PY) { $env:BITRAIL_BR_PY } else { "__BITRAIL_BR_PY__" }
    $off = $MyInvocation.OffsetInLine - 1
    if ($off -ge 0 -and $MyInvocation.Line -and $MyInvocation.Line.Length -gt $off) {
        $sub = $MyInvocation.Line.Substring($off)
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
            & python $brScript @parsedArgs
            return
        }
    }
    & python $brScript @Rest
}

Register-ArgumentCompleter -CommandName br -ParameterName Rest -ScriptBlock {
    param($commandName, $parameterName, $wordToComplete, $commandAst, $fakeBoundParameters)
    $brScript = if ($env:BITRAIL_BR_PY) { $env:BITRAIL_BR_PY } else { "__BITRAIL_BR_PY__" }
    $items = & python $brScript complete $wordToComplete 2>$null
    foreach ($it in $items) {
        $val = "$it".Trim()
        if ($val) {
            [System.Management.Automation.CompletionResult]::new($val, $val, 'ParameterValue', $val)
        }
    }
}
