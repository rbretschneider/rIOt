# rIOt agent installer for Windows (AGENT-UPDATE-001). PowerShell 5.1.
#
# One script for a fresh install, the one-time move from the old layout
# (C:\Program Files\riot\riot-agent.exe) and a later launcher upgrade. It is
# published with every release. The release workflow stamps the version and the
# launcher hash into it, and signs it. A copy that was not stamped refuses to run.
#
# Download it into a folder of your own, then run it from an elevated prompt:
#
#   powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File .\install-windows.ps1 -Server https://riot.example:7331 -KeyFile .\key.txt
#
# Parameters:
#   -Server URL             rIOt server (required for a fresh install only)
#   -KeyFile FILE           file with the registration key (first line)
#   -BootstrapKeyFile FILE  file with the enrollment key (first line)
#   -Fingerprint F          server certificate pin
#   -AssetDir DIR           use files already downloaded (same checks)
#   -Key K, -BootstrapKey K same as the file forms; visible in the process list
#                           of this machine, so prefer the file forms
#
# Exit codes: 0 done or nothing to do; 1 failed, former state restored;
# 2 usage, missing input or rights; 3 verification failed; 4 unsafe folder;
# 6 older version refused; 7 failed and the restore is incomplete.
param(
    [string]$Server = '',
    [string]$Key = '',
    [string]$BootstrapKey = '',
    [string]$KeyFile = '',
    [string]$BootstrapKeyFile = '',
    [string]$Fingerprint = '',
    [string]$AssetDir = ''
)

# Safe environment before the first cmdlet that loads a module (SEC-002).
$env:PSModulePath = [System.IO.Path]::Combine($PSHOME, 'Modules')
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0

# Stamped by the release workflow (stamp-installers.sh).
$script:StampVersion = '@@RIOT_VERSION@@'
$script:StampSha256 = '@@SHA256_LAUNCHER_WINDOWS_AMD64@@'

$script:ReleaseBase = 'https://github.com/rbretschneider/rIOt/releases/download'
$script:ScriptAsset = 'install-windows.ps1'
$script:TaskName = 'rIOt agent'
$script:LauncherAsset = 'riot-launcher-windows-amd64.exe'
$script:AgentAsset = 'riot-agent-windows-amd64.exe'

# The whole run normally ends within 15 minutes (NFR-006; a hung system tool can add a few minutes): downloads together 150 seconds,
# the idle wait 2 minutes, the healthy wait 2 minutes, the trial wait 7 minutes
# (longer than the 5 minute confirmation plus a rollback). Nothing is changed
# unless the time left covers the waits after the change.
$script:OverallSeconds = 900
$script:DownloadBudgetSeconds = 150
$script:IdleBudgetSeconds = 120
$script:StartTime = Get-Date
$script:DownloadStart = Get-Date
$script:WaitTrialSeconds = 420
$script:WaitHealthySeconds = 120

$script:ExitCode = 0
$script:TmpDir = ''
$script:Case = ''
# The critical section starts at Save-Backup (CanRestore). From then on EVERY
# way out except the two exceptions (NoRestore: "uninstalled" during the install,
# and a failed trial after a healthy launcher upgrade) goes through
# Restore-Former at the single exit point in Invoke-Script, keeping its own
# exit code (4 for an unsafe folder).
$script:CanRestore = $false
$script:NoRestore = $false
$script:EntryTouched = $false
$script:LauncherSaved = $false
$script:ConfigCreated = $false
$script:LauncherHealthy = $false
$script:StagedId = ''

# ---------------------------------------------------------------- output

function Write-Say([string]$Text) { Write-Host ('==> ' + $Text) }
function Write-Warn([string]$Text) { [Console]::Error.WriteLine('WARNING: ' + $Text) }

# Fail ends the script with a code. The wrapper at the bottom turns it into
# the exit code after the clean-up.
function Fail([int]$Code, [string]$Text) {
    [Console]::Error.WriteLine('ERROR: ' + $Text)
    $script:ExitCode = $Code
    throw 'RIOT_EXIT'
}

# ---------------------------------------------------------------- native programs

function ConvertTo-QuotedArgument([string]$Text) {
    if ($Text.Length -gt 0 -and $Text -notmatch '[\s"]') { return $Text }
    return '"' + ($Text -replace '"', '\"') + '"'
}

# Runs a program by absolute path. Output is captured, never mixed into the
# error stream, so $ErrorActionPreference cannot turn it into an exception.
function Invoke-Native([string]$Exe, [string[]]$Arguments, [int]$TimeoutSeconds = 120, [bool]$Show = $false) {
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $Exe
    $psi.Arguments = (($Arguments | ForEach-Object { ConvertTo-QuotedArgument $_ }) -join ' ')
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.RedirectStandardInput = $true
    $psi.EnvironmentVariables['PROGRAMDATA'] = $script:ProgramData
    $proc = [System.Diagnostics.Process]::Start($psi)
    $proc.StandardInput.Close()
    $outTask = $proc.StandardOutput.ReadToEndAsync()
    $errTask = $proc.StandardError.ReadToEndAsync()
    $timedOut = $false
    if (-not $proc.WaitForExit($TimeoutSeconds * 1000)) {
        $timedOut = $true
        try { $proc.Kill() } catch { }
    }
    $proc.WaitForExit()
    $out = $outTask.Result
    $err = $errTask.Result
    if ($Show) {
        if ($out.Length -gt 0) { Write-Host $out.TrimEnd() }
        if ($err.Length -gt 0) { [Console]::Error.WriteLine($err.TrimEnd()) }
    }
    $code = $proc.ExitCode
    if ($timedOut) { $code = 12 }
    return New-Object PSObject -Property @{ ExitCode = $code; Out = $out; Err = $err; TimedOut = $timedOut }
}

# ---------------------------------------------------------------- inputs

function Assert-SafeValue([string]$Name, [string]$Value) {
    if ($Value -notmatch '^[\x21-\x7E]+\z') {
        Fail 2 ($Name + ' contains a space, control or non-ASCII character.')
    }
    if ($Value -match '["''\\]') {
        Fail 2 ($Name + ' contains a quote or a backslash.')
    }
}

function Test-ReparsePoint([string]$Path) {
    $item = Get-Item -LiteralPath $Path -Force
    return (($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0)
}

# True for anything at the path, a link (also a broken one) included.
function Test-AnyEntry([string]$Path) {
    if (Test-Path -LiteralPath $Path) { return $true }
    try { [void](Get-Item -LiteralPath $Path -Force -ErrorAction Stop); return $true } catch { return $false }
}

function Read-SecretFile([string]$Name, [string]$Path) {
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) { Fail 2 ($Name + ': ' + $Path + ' is not a file.') }
    if (Test-ReparsePoint $Path) { Fail 2 ($Name + ': ' + $Path + ' is a link.') }
    $info = New-Object System.IO.FileInfo($Path)
    if ($info.Length -gt 4096) { Fail 2 ($Name + ': ' + $Path + ' is larger than 4096 bytes.') }
    $text = [System.IO.File]::ReadAllText($info.FullName)
    $line = ($text -split "`n")[0].TrimEnd("`r")
    if ($line.Length -eq 0) { Fail 2 ($Name + ': ' + $Path + ' is empty.') }
    return $line
}

function Read-Inputs {
    if ($script:KeyFileArg.Length -gt 0) { $script:KeyArg = Read-SecretFile '-KeyFile' $script:KeyFileArg }
    if ($script:BootstrapFileArg.Length -gt 0) { $script:BootstrapArg = Read-SecretFile '-BootstrapKeyFile' $script:BootstrapFileArg }
    if ($script:ServerArg.Length -gt 0) {
        Assert-SafeValue '-Server' $script:ServerArg
        if ($script:ServerArg -notmatch '^https?://.+\z') { Fail 2 '-Server must start with http:// or https://.' }
    }
    if ($script:KeyArg.Length -gt 0) { Assert-SafeValue 'the registration key' $script:KeyArg }
    if ($script:BootstrapArg.Length -gt 0) { Assert-SafeValue 'the bootstrap key' $script:BootstrapArg }
    if ($script:FingerprintArg.Length -gt 0) { Assert-SafeValue '-Fingerprint' $script:FingerprintArg }
}

function Assert-Stamp {
    if ($script:StampVersion -notmatch '^[0-9]+\.[0-9]+\.[0-9]+\z') {
        Fail 2 'This script was not stamped by a release (version). Download install-windows.ps1 from the release page.'
    }
    if ($script:StampSha256 -cnotmatch '^[0-9a-f]{64}\z') {
        Fail 2 'This script was not stamped by a release (launcher hash). Download install-windows.ps1 from the release page.'
    }
}

# ---------------------------------------------------------------- small helpers

function Get-Sha256([string]$Path) {
    $stream = [System.IO.File]::Open($Path, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, [System.IO.FileShare]::Read)
    try {
        $sha = [System.Security.Cryptography.SHA256]::Create()
        try {
            $bytes = $sha.ComputeHash($stream)
        } finally { $sha.Dispose() }
    } finally { $stream.Dispose() }
    return (($bytes | ForEach-Object { $_.ToString('x2') }) -join '')
}

# The one checksums.txt entry for exactly this asset name, or $null.
function Get-ListedHash([string]$Asset) {
    $found = @()
    foreach ($line in [System.IO.File]::ReadAllLines((Join-Path $script:TmpDir 'checksums.txt'))) {
        $parts = $line.Trim() -split '\s+'
        if ($parts.Count -eq 2) {
            $name = $parts[1].TrimStart('*')
            if ($name -ceq $Asset) { $found += $parts[0] }
        }
    }
    if ($found.Count -ne 1) { return $null }
    if ($found[0] -cnotmatch '^[0-9a-f]{64}\z') { return $null }
    return $found[0]
}

function Test-VersionGreater([string]$A, [string]$B) {
    $pa = $A.Split('.')
    $pb = $B.Split('.')
    for ($i = 0; $i -lt 3; $i++) {
        $x = [int]$pa[$i]
        $y = [int]$pb[$i]
        if ($x -gt $y) { return $true }
        if ($x -lt $y) { return $false }
    }
    return $false
}

function Get-EmbeddedVersion([string]$Path) {
    $res = Invoke-Native (Join-Path $script:TmpDir 'riot-launcher.exe') @('version', '--agent', $Path) 60
    if ($res.ExitCode -ne 0) { return '' }
    $m = [regex]::Match($res.Out, '[0-9]+\.[0-9]+\.[0-9]+')
    if ($m.Success) { return $m.Value }
    return ''
}

function Get-RandomName {
    $bytes = New-Object 'byte[]' 8
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    return (($bytes | ForEach-Object { $_.ToString('x2') }) -join '')
}

# ---------------------------------------------------------------- folders and security

$script:SidSystem = New-Object System.Security.Principal.SecurityIdentifier('S-1-5-18')
$script:SidAdmins = New-Object System.Security.Principal.SecurityIdentifier('S-1-5-32-544')

function New-ProtectedSecurity([bool]$IsDirectory) {
    if ($IsDirectory) {
        $sec = New-Object System.Security.AccessControl.DirectorySecurity
        $inherit = [System.Security.AccessControl.InheritanceFlags]'ContainerInherit,ObjectInherit'
    } else {
        $sec = New-Object System.Security.AccessControl.FileSecurity
        $inherit = [System.Security.AccessControl.InheritanceFlags]::None
    }
    # The default owner of an elevated token can be the user: set Administrators.
    $sec.SetOwner($script:SidAdmins)
    $sec.SetAccessRuleProtection($true, $false)
    foreach ($sid in @($script:SidSystem, $script:SidAdmins)) {
        $rule = New-Object System.Security.AccessControl.FileSystemAccessRule($sid, [System.Security.AccessControl.FileSystemRights]::FullControl, $inherit, [System.Security.AccessControl.PropagationFlags]::None, [System.Security.AccessControl.AccessControlType]::Allow)
        $sec.AddAccessRule($rule)
    }
    return $sec
}

# Set-AdminOwner: a file the script creates in the layout must end up owned by
# Administrators (the strict rule of the launcher), whoever the token's default
# owner is. Only the owner is written; the rules are inherited from the folder.
function Set-AdminOwner([string]$Path) {
    $sec = New-Object System.Security.AccessControl.FileSecurity
    $sec.SetOwner($script:SidAdmins)
    [System.IO.File]::SetAccessControl($Path, $sec)
}

# A folder we just created must be ours: owner, protected rules, nothing else.
function Assert-OwnFolder([string]$Path) {
    $item = Get-Item -LiteralPath $Path -Force
    if (($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0) { Fail 4 ($Path + ' is a link.') }
    $acl = Get-Acl -LiteralPath $Path
    $owner = $acl.GetOwner([System.Security.Principal.SecurityIdentifier]).Value
    $okOwner = @('S-1-5-32-544', 'S-1-5-18', 'S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464')
    if ($okOwner -notcontains $owner) { Fail 4 ($Path + ' has an unexpected owner.') }
    if (-not $acl.AreAccessRulesProtected) { Fail 4 ($Path + ' inherits permissions.') }
    foreach ($rule in $acl.GetAccessRules($true, $false, [System.Security.Principal.SecurityIdentifier])) {
        if ($rule.IdentityReference.Value -ne 'S-1-5-18' -and $rule.IdentityReference.Value -ne 'S-1-5-32-544') {
            Fail 4 ($Path + ' gives rights to someone else.')
        }
    }
}

# Created with its final owner and protected rules in the create call. A folder
# that is already there is an error, never reused (SEC-001).
function New-ProtectedDirectory([string]$Path) {
    if (Test-Path -LiteralPath $Path) { Fail 1 ($Path + ' already exists; it appeared after the folder check.') }
    $info = New-Object System.IO.DirectoryInfo($Path)
    $info.Create((New-ProtectedSecurity $true))
    Assert-OwnFolder $Path
}

function Confirm-Folder([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { New-ProtectedDirectory $Path }
}

function Remove-InstallLeftovers {
    foreach ($dir in (Get-ChildItem -LiteralPath $script:ProgramFiles -Directory -Force -Filter 'riot-install-*' -ErrorAction SilentlyContinue)) {
        if (($dir.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -eq 0) {
            Remove-Item -LiteralPath $dir.FullName -Recurse -Force -ErrorAction SilentlyContinue
        }
    }
}

function Remove-TempDir {
    if ($script:TmpDir.Length -gt 0 -and (Test-Path -LiteralPath $script:TmpDir)) {
        if (-not (Test-ReparsePoint $script:TmpDir)) {
            Remove-Item -LiteralPath $script:TmpDir -Recurse -Force -ErrorAction SilentlyContinue
        }
    }
}

function New-TempDir {
    Remove-InstallLeftovers
    $path = Join-Path $script:ProgramFiles ('riot-install-' + (Get-RandomName))
    New-ProtectedDirectory $path
    $script:TmpDir = $path
}

# ---------------------------------------------------------------- assets

function Copy-Asset([string]$Name) {
    $src = Join-Path $script:AssetDirArg $Name
    if (-not (Test-Path -LiteralPath $src -PathType Leaf)) { Fail 2 ($src + ' is missing or not a file.') }
    if (Test-ReparsePoint $src) { Fail 2 ($src + ' is a link.') }
    Copy-Item -LiteralPath $src -Destination (Join-Path $script:TmpDir $Name)
}

function Get-Asset([string]$Name, [long]$MaxBytes) {
    $url = $script:ReleaseBase + '/v' + $script:StampVersion + '/' + $Name
    $dest = Join-Path $script:TmpDir $Name
    [System.Net.ServicePointManager]::SecurityProtocol = [System.Net.SecurityProtocolType]::Tls12
    $req = [System.Net.HttpWebRequest]::Create($url)
    $req.Timeout = 60000
    $req.ReadWriteTimeout = 60000
    $req.AllowAutoRedirect = $true
    $left = $script:DownloadBudgetSeconds - ((Get-Date) - $script:DownloadStart).TotalSeconds
    if ($left -lt 5) { Fail 3 ('The downloads took longer than ' + $script:DownloadBudgetSeconds + ' seconds together.') }
    $started = Get-Date
    try {
        $resp = $req.GetResponse()
    } catch {
        Fail 3 ('Could not download ' + $Name + ' from release v' + $script:StampVersion + '.')
    }
    try {
        if ($resp.ResponseUri.Scheme -ne 'https') { Fail 3 ('The download of ' + $Name + ' was redirected to a non-HTTPS address.') }
        $in = $resp.GetResponseStream()
        $out = [System.IO.File]::Open($dest, [System.IO.FileMode]::CreateNew, [System.IO.FileAccess]::Write, [System.IO.FileShare]::None)
        try {
            $buf = New-Object 'byte[]' 65536
            $total = 0L
            while (($n = $in.Read($buf, 0, $buf.Length)) -gt 0) {
                $total += $n
                if ($total -gt $MaxBytes) { Fail 3 ($Name + ' is larger than its limit.') }
                if (((Get-Date) - $started).TotalSeconds -gt $left) { Fail 3 ('The downloads took longer than ' + $script:DownloadBudgetSeconds + ' seconds together.') }
                $out.Write($buf, 0, $n)
            }
        } finally { $out.Dispose() }
    } finally { $resp.Close() }
}

function Get-Assets {
    $script:DownloadStart = Get-Date
    foreach ($name in @($script:LauncherAsset, $script:AgentAsset, 'checksums.txt', 'checksums.txt.sig')) {
        if ($script:AssetDirArg.Length -gt 0) {
            Copy-Asset $name
        } elseif ($name -like 'checksums.txt*') {
            Get-Asset $name 1048576
        } else {
            Get-Asset $name 67108864
        }
    }
}

function Test-Downloads {
    $actual = Get-Sha256 (Join-Path $script:TmpDir $script:LauncherAsset)
    if ($actual -ne $script:StampSha256) {
        Fail 3 'The launcher does not match the hash stamped into this script. Nothing was changed.'
    }
    Copy-Item -LiteralPath (Join-Path $script:TmpDir $script:LauncherAsset) -Destination $script:TmpLauncher
    Set-AdminOwner $script:TmpLauncher
    $res = Invoke-Native $script:TmpLauncher @('verify', '--dir', $script:TmpDir, '--agent-asset', $script:AgentAsset, '--launcher-asset', $script:LauncherAsset, '--script-file', $script:ScriptFile, '--script-asset', $script:ScriptAsset) 120 $true
    if ($res.ExitCode -ne 0) { Fail 3 'Verification against the signed checksum list failed. Nothing was changed.' }
}

# ---------------------------------------------------------------- folder check

# Write-FolderHelp: the text after exit 4. It never repairs anything. When the
# named item is in or under one of our two root folders, it prints the exact
# commands for that root (an operator who has looked first runs them).
function Write-FolderHelp([string]$Text) {
    [Console]::Error.WriteLine($Text)
    [Console]::Error.WriteLine('')
    [Console]::Error.WriteLine('A folder or file that the agent is loaded from can be changed by someone other')
    [Console]::Error.WriteLine('than SYSTEM and Administrators. Nothing was changed, and this script never repairs it.')
    $named = @()
    foreach ($root in @($script:RiotDataDir, $script:RiotProgramDir)) {
        if ($Text -imatch ([regex]::Escape($root) + '(?![A-Za-z0-9_-])')) { $named += $root }
    }
    if ($named.Count -eq 0) {
        [Console]::Error.WriteLine('To look at the item named above, run:   icacls "<path>"')
        [Console]::Error.WriteLine('Fix the owner and permissions yourself, or rename the folder out of the way,')
        [Console]::Error.WriteLine('then run this script again.')
        return
    }
    foreach ($root in $named) {
        [Console]::Error.WriteLine('')
        [Console]::Error.WriteLine('The item is under ' + $root + ', which is one of the folders of the agent.')
        [Console]::Error.WriteLine('Folders made by hand often inherit rights for ordinary users. Do this in an')
        [Console]::Error.WriteLine('elevated prompt, one step at a time:')
        [Console]::Error.WriteLine('  1. Look at the files:   icacls "' + $root + '" /T')
        [Console]::Error.WriteLine('     Check that agent.yaml names your own server and that nothing is there that')
        [Console]::Error.WriteLine('     you did not put there. These commands give SYSTEM and Administrators')
        [Console]::Error.WriteLine('     everything below the folder, including anything planted.')
        [Console]::Error.WriteLine('  2. Then run these three commands:')
        [Console]::Error.WriteLine('  icacls "' + $root + '" /setowner "*S-1-5-32-544" /T /C /L')
        [Console]::Error.WriteLine('  icacls "' + $root + '" /inheritance:r /grant:r "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F"')
        [Console]::Error.WriteLine('  icacls "' + $root + '\*" /reset /T /C /L')
    }
    [Console]::Error.WriteLine('')
    [Console]::Error.WriteLine('Then run this script again.')
}

function Invoke-Check([bool]$BeforeInstall) {
    $argList = @('check')
    if ($BeforeInstall) { $argList += '--before-install' }
    $res = Invoke-Native $script:TmpLauncher $argList 120
    if ($res.ExitCode -eq 0) { return }
    $text = ($res.Out + $res.Err).Trim()
    if ($res.ExitCode -eq 4) {
        Write-FolderHelp $text
        $script:ExitCode = 4
        throw 'RIOT_EXIT'
    }
    [Console]::Error.WriteLine($text)
    Fail 1 ('The folder check failed (exit ' + $res.ExitCode + ').')
}

function Confirm-AllFolders {
    Confirm-Folder $script:RiotProgramDir
    Confirm-Folder $script:BinDir
    Confirm-Folder $script:RiotDataDir
    Confirm-Folder $script:StateDir
    Confirm-Folder $script:LogDir
}

# ---------------------------------------------------------------- start entry

function Test-Task {
    $res = Invoke-Native $script:Schtasks @('/Query', '/TN', $script:TaskName) 60
    return ($res.ExitCode -eq 0)
}

function Get-TaskXml {
    $res = Invoke-Native $script:Schtasks @('/Query', '/TN', $script:TaskName, '/XML') 60
    if ($res.ExitCode -ne 0) { return '' }
    return $res.Out
}

function Get-RiotProcesses {
    $found = @()
    foreach ($p in @(Get-Process -Name 'riot-launcher', 'riot-agent' -ErrorAction SilentlyContinue)) {
        $path = ''
        try { $path = $p.Path } catch { }
        if ($path -like ($script:RiotProgramDir + '\*')) { $found += $p }
    }
    return $found
}

# Disable first, so the one-minute trigger cannot start it again, then end it.
function Stop-Entry {
    if (Test-Task) {
        [void](Invoke-Native $script:Schtasks @('/Change', '/TN', $script:TaskName, '/DISABLE') 60)
        [void](Invoke-Native $script:Schtasks @('/End', '/TN', $script:TaskName) 60)
    }
    for ($i = 0; $i -lt 45; $i++) {
        if (@(Get-RiotProcesses).Count -eq 0) { return $true }
        if ($i -eq 30) {
            foreach ($p in (Get-RiotProcesses)) { try { $p.Kill() } catch { } }
        }
        Start-Sleep -Seconds 1
    }
    return (@(Get-RiotProcesses).Count -eq 0)
}

function Start-Entry {
    [void](Invoke-Native $script:Schtasks @('/Change', '/TN', $script:TaskName, '/ENABLE') 60)
    $res = Invoke-Native $script:Schtasks @('/Run', '/TN', $script:TaskName) 60
    return ($res.ExitCode -eq 0)
}

function Get-TaskXmlText {
    $cmd = $script:LauncherPath
    return @"
<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.4" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>rIOt agent launcher</Description>
  </RegistrationInfo>
  <Triggers>
    <BootTrigger>
      <Enabled>true</Enabled>
    </BootTrigger>
    <TimeTrigger>
      <Repetition>
        <Interval>PT1M</Interval>
        <StopAtDurationEnd>false</StopAtDurationEnd>
      </Repetition>
      <StartBoundary>2020-01-01T00:00:00</StartBoundary>
      <Enabled>true</Enabled>
    </TimeTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>S-1-5-18</UserId>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>true</Hidden>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>$cmd</Command>
      <Arguments>run</Arguments>
    </Exec>
  </Actions>
</Task>
"@
}

# Replaces the task of the same name. /F overwrites; the XML file is UTF-16.
function Install-Task([string]$XmlText) {
    $file = Join-Path $script:TmpDir 'task.xml'
    [System.IO.File]::WriteAllText($file, $XmlText, [System.Text.Encoding]::Unicode)
    $res = Invoke-Native $script:Schtasks @('/Create', '/TN', $script:TaskName, '/XML', $file, '/F') 60
    return ($res.ExitCode -eq 0)
}

# ---------------------------------------------------------------- config

function Write-Config {
    $lines = New-Object System.Collections.ArrayList
    [void]$lines.Add('server:')
    [void]$lines.Add('  url: "' + $script:ServerArg + '"')
    [void]$lines.Add('  tls_verify: true')
    if ($script:KeyArg.Length -gt 0) { [void]$lines.Add('  api_key: "' + $script:KeyArg + '"') }
    if ($script:FingerprintArg.Length -gt 0) { [void]$lines.Add('  server_cert_pin: "' + $script:FingerprintArg + '"') }
    if ($script:BootstrapArg.Length -gt 0) { [void]$lines.Add('  bootstrap_key: "' + $script:BootstrapArg + '"') }
    foreach ($l in @('', 'agent:', '  poll_interval: 60', '  heartbeat_interval: 15', '',
            'collectors:', '  enabled:', '    - system', '    - cpu', '    - memory', '    - disk', '    - network',
            '    - os_info', '    - updates', '    - services', '    - processes', '    - security', '',
            'commands:', '  allow_reboot: false', '  allow_shutdown: false', '  allow_patching: false', '',
            'host_terminal:', '  enabled: false', '', 'docker:', '  enabled: "false"')) {
        [void]$lines.Add($l)
    }
    $text = (($lines.ToArray()) -join "`n") + "`n"
    $bytes = (New-Object System.Text.UTF8Encoding($false)).GetBytes($text)
    $tmp = $script:ConfigFile + '.new'
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Force }
    # The file exists with SYSTEM and Administrators only from its first byte.
    $fs = New-Object System.IO.FileStream($tmp, [System.IO.FileMode]::CreateNew, [System.Security.AccessControl.FileSystemRights]::Modify, [System.IO.FileShare]::None, 4096, [System.IO.FileOptions]::None, (New-ProtectedSecurity $false))
    try { $fs.Write($bytes, 0, $bytes.Length) } finally { $fs.Dispose() }
    Set-AdminOwner $tmp
    Move-Item -LiteralPath $tmp -Destination $script:ConfigFile -Force
}

# ---------------------------------------------------------------- undo

function Remove-NewLayout {
    foreach ($f in @($script:LauncherPath, $script:LauncherPrev, $script:AgentPath, $script:AgentPrev, $script:AgentNew, ($script:LauncherPath + '.new'))) {
        if (Test-Path -LiteralPath $f) { Remove-Item -LiteralPath $f -Force -ErrorAction SilentlyContinue }
    }
    if (Test-Path -LiteralPath $script:StateDir) { Remove-Item -LiteralPath $script:StateDir -Recurse -Force -ErrorAction SilentlyContinue }
    if (Test-Path -LiteralPath $script:BinDir) { Remove-Item -LiteralPath $script:BinDir -Force -ErrorAction SilentlyContinue }
}

function Write-ManualStep {
    [Console]::Error.WriteLine('')
    [Console]::Error.WriteLine('The restore did not complete. To finish it by hand, in an elevated prompt:')
    [Console]::Error.WriteLine('  1. schtasks /End /TN "' + $script:TaskName + '"')
    [Console]::Error.WriteLine('  2. schtasks /Create /TN "' + $script:TaskName + '" /XML "' + (Join-Path $script:BackupDir 'task.xml') + '" /F')
    [Console]::Error.WriteLine('  3. schtasks /Run /TN "' + $script:TaskName + '"')
    [Console]::Error.WriteLine('The saved files are in ' + $script:BackupDir + '.')
}

# Puts the machine back as it was. Returns $false when something is left over.
function Restore-Former([string]$What) {
    $ok = $true
    $touched = $script:EntryTouched
    if ($script:ConfigCreated) { Remove-Item -LiteralPath $script:ConfigFile -Force -ErrorAction SilentlyContinue }
    if ($touched) {
        if (-not (Stop-Entry)) { Write-Warn 'the start entry did not stop'; $ok = $false }
    }
    $backupXml = Join-Path $script:BackupDir 'task.xml'
    switch ($What) {
        'move' {
            if ($touched) {
                if (Test-Path -LiteralPath $backupXml) {
                    $res = Invoke-Native $script:Schtasks @('/Create', '/TN', $script:TaskName, '/XML', $backupXml, '/F') 60
                    if ($res.ExitCode -ne 0) { $ok = $false } else { if (-not (Start-Entry)) { $ok = $false } }
                } else {
                    [void](Invoke-Native $script:Schtasks @('/Delete', '/TN', $script:TaskName, '/F') 60)
                }
            }
            Remove-NewLayout
        }
        'fresh' {
            if ($touched) { [void](Invoke-Native $script:Schtasks @('/Delete', '/TN', $script:TaskName, '/F') 60) }
            Remove-NewLayout
        }
        'upgrade' {
            if ($touched) {
                if ($script:LauncherSaved -and (Test-Path -LiteralPath $script:LauncherPrev)) {
                    try { Move-Item -LiteralPath $script:LauncherPrev -Destination $script:LauncherPath -Force } catch { $ok = $false }
                }
                if (Test-Path -LiteralPath $backupXml) {
                    $res = Invoke-Native $script:Schtasks @('/Create', '/TN', $script:TaskName, '/XML', $backupXml, '/F') 60
                    if ($res.ExitCode -ne 0) { $ok = $false }
                }
                if ($ok) { if (-not (Start-Entry)) { $ok = $false } }
            }
        }
    }
    if ($ok -and (Test-Path -LiteralPath $script:BackupDir)) { Remove-Item -LiteralPath $script:BackupDir -Recurse -Force -ErrorAction SilentlyContinue }
    return $ok
}

# Stop-AndRestore ends the script with the reason. The restore itself happens at
# the single exit point (Invoke-Script), so no caller can forget it.
function Stop-AndRestore([string]$Reason, [int]$Code = 1) {
    Fail $Code $Reason
}

# ---------------------------------------------------------------- waiting

function Stop-ForWait([int]$Code) {
    switch ($Code) {
        13 { $script:NoRestore = $true; Fail 1 'The device was uninstalled from the dashboard during the install. Nothing was restored.' }
        10 { Stop-AndRestore 'The new agent did not pass its trial and was rolled back.' }
        11 { Stop-AndRestore 'The launcher refused the new agent.' }
        12 { Stop-AndRestore 'The launcher gave no result within the time limit.' }
        default { Stop-AndRestore ('Waiting for the launcher failed (exit ' + $Code + ').') }
    }
}

function Wait-Healthy {
    $res = Invoke-Native $script:LauncherPath @('wait', '--healthy', '--launcher-version', $script:StampVersion, '--timeout', [string]$script:WaitHealthySeconds) ($script:WaitHealthySeconds + 30) $true
    if ($res.ExitCode -eq 0) { $script:LauncherHealthy = $true; return }
    Stop-ForWait $res.ExitCode
}

function Wait-Id([string]$Id) {
    $res = Invoke-Native $script:LauncherPath @('wait', '--id', $Id, '--timeout', [string]$script:WaitTrialSeconds) ($script:WaitTrialSeconds + 30) $true
    if ($res.ExitCode -eq 0) { return }
    if ($script:Case -eq 'upgrade' -and $script:LauncherHealthy -and $res.ExitCode -ne 13) {
        $why = 'The new agent did not pass its trial. The launcher is upgraded and the previous agent runs.'
        if ($res.ExitCode -eq 12) { $why = 'The trial gave no result within the time limit. The launcher is upgraded and finishes the trial by itself; look at the dashboard for the result.' }
        if (Test-Path -LiteralPath $script:BackupDir) { Remove-Item -LiteralPath $script:BackupDir -Recurse -Force -ErrorAction SilentlyContinue }
        # The launcher is upgraded and works: keep it.
        $script:NoRestore = $true
        Fail 1 $why
    }
    Stop-ForWait $res.ExitCode
}

# ---------------------------------------------------------------- stage

function Invoke-Stage {
    $script:StagedId = ''
    $argList = @('stage', '--dir', $script:TmpDir, '--agent-asset', $script:AgentAsset)
    # A link counts too, so the launcher can print its SEC-004 warning.
    if ($script:Case -eq 'move' -and (Test-AnyEntry $script:OldAgent)) { $argList += @('--installed', $script:OldAgent) }
    $res = Invoke-Native $script:LauncherPath $argList 180
    # warning lines on stderr are for the operator
    if ($res.Err.Trim().Length -gt 0) { [Console]::Error.WriteLine($res.Err.TrimEnd()) }
    if ($res.ExitCode -ne 0) {
        switch ($res.ExitCode) {
            4 { Stop-AndRestore 'A folder is not safe for the agent.' 4 }
            5 { Stop-AndRestore 'Another launcher is running. Stop it and run this script again.' 5 }
            6 { Stop-AndRestore 'The launcher refused an older agent version.' 6 }
            default { Stop-AndRestore ('Staging the agent failed (exit ' + $res.ExitCode + ').') }
        }
    }
    $last = ($res.Out.Trim() -split "`n")[-1].Trim()
    if ($last -eq 'same') { return }
    if ($last -cmatch '^staged ([0-9a-f]{32})\z') { $script:StagedId = $Matches[1]; return }
    Stop-AndRestore 'The launcher answered something unexpected while staging.'
}

# ---------------------------------------------------------------- the work

function Find-Case {
    if (Test-Path -LiteralPath $script:LauncherPath) { return 'upgrade' }
    if ((Test-Path -LiteralPath $script:OldAgent) -or (Test-Task)) { return 'move' }
    return 'fresh'
}

function Resume-Interrupted {
    if (-not (Test-Path -LiteralPath $script:BackupDir)) { return }
    $caseFile = Join-Path $script:BackupDir 'case'
    $saved = ''
    if ((Test-Path -LiteralPath $caseFile -PathType Leaf) -and -not (Test-ReparsePoint $caseFile)) {
        $saved = ([System.IO.File]::ReadAllText($caseFile)).Trim()
    }
    if (@('move', 'fresh', 'upgrade') -notcontains $saved) {
        Fail 1 ($script:BackupDir + ' exists but its case file is not valid. Look at it, rename it and run this script again.')
    }
    Write-Say ('An earlier run was interrupted (' + $saved + ')')
    $healthy = $false
    if ((Test-Path -LiteralPath $script:LauncherPath) -and (Test-Task)) {
        $res = Invoke-Native $script:LauncherPath @('wait', '--healthy', '--launcher-version', $script:StampVersion, '--timeout', '20') 60
        if ($res.ExitCode -eq 0) { $healthy = $true }
    }
    if ($healthy) {
        # healthy is true from the first contact, not from the commit: a trial may
        # still run, and then the old agent and the backup are still needed.
        Wait-LauncherIdle
        Write-Say 'The new layout is healthy; finishing the cleanup'
        if ($saved -eq 'move' -and (Test-Path -LiteralPath $script:OldAgent)) { Remove-Item -LiteralPath $script:OldAgent -Force }
        Remove-Item -LiteralPath $script:BackupDir -Recurse -Force
        return
    }
    Write-Say 'The new layout is not healthy; restoring the former state'
    $script:Case = $saved
    $script:EntryTouched = $true
    $script:LauncherSaved = (Test-Path -LiteralPath $script:LauncherPrev)
    if (-not (Restore-Former $saved)) {
        Write-ManualStep
        $script:ExitCode = 7
        throw 'RIOT_EXIT'
    }
}

function Assert-NotOlder {
    $installed = ''
    if (Test-Path -LiteralPath $script:AgentPath) { $installed = Get-EmbeddedVersion $script:AgentPath }
    if ($installed.Length -eq 0 -and (Test-Path -LiteralPath $script:OldAgent) -and -not (Test-ReparsePoint $script:OldAgent)) {
        $installed = Get-EmbeddedVersion $script:OldAgent
    }
    if ($installed.Length -gt 0 -and (Test-VersionGreater $installed $script:StampVersion)) {
        Fail 6 ('The installed agent (' + $installed + ') is newer than this release (' + $script:StampVersion + '). Nothing was changed.')
    }
}

function Test-NothingToDo {
    if (-not (Test-Path -LiteralPath $script:LauncherPath)) { return $false }
    if (-not (Test-Path -LiteralPath $script:AgentPath)) { return $false }
    if (Test-Path -LiteralPath $script:BackupDir) { return $false }
    if ((Get-Sha256 $script:LauncherPath) -ne $script:StampSha256) { return $false }
    $want = Get-ListedHash $script:AgentAsset
    if ($null -eq $want) { return $false }
    if ((Get-Sha256 $script:AgentPath) -ne $want) { return $false }
    $xml = Get-TaskXml
    if ($xml.Length -eq 0) { return $false }
    if ($xml.IndexOf($script:LauncherPath, [System.StringComparison]::OrdinalIgnoreCase) -lt 0) { return $false }
    if ($xml -match '<Enabled>\s*false\s*</Enabled>') { return $false }
    $running = $false
    foreach ($p in (Get-RiotProcesses)) { if ($p.ProcessName -eq 'riot-launcher') { $running = $true } }
    return $running
}

function Save-Backup {
    # The critical section starts here: any failure from now on restores.
    $script:CanRestore = $true
    New-ProtectedDirectory $script:BackupDir
    $xml = Get-TaskXml
    if ($xml.Length -gt 0) {
        $taskFile = Join-Path $script:BackupDir 'task.xml'
        [System.IO.File]::WriteAllText($taskFile, $xml, [System.Text.Encoding]::Unicode)
        Set-AdminOwner $taskFile
    }
    $caseFile = Join-Path $script:BackupDir 'case'
    [System.IO.File]::WriteAllText($caseFile, ($script:Case + "`n"), (New-Object System.Text.UTF8Encoding($false)))
    Set-AdminOwner $caseFile
}

# A running trial must not be cut off by a launcher upgrade (ADD section 7).
# Waits up to 2 minutes (IdleBudgetSeconds) for the launcher state to be idle; otherwise exit 1 and
# nothing is changed.
function Get-LauncherState {
    $f = Join-Path $script:StateDir 'launcher.json'
    if (-not (Test-Path -LiteralPath $f -PathType Leaf) -or (Test-ReparsePoint $f)) { return 'idle' }
    try { $text = [System.IO.File]::ReadAllText($f) } catch { return 'unknown' }
    if ($text -match '"state"\s*:\s*"(idle|ready|trial|rollback)"') { return $Matches[1] }
    return 'idle'
}

function Wait-LauncherIdle {
    if (-not (Test-Task)) { return }
    for ($i = 0; $i -lt [int]($script:IdleBudgetSeconds / 3); $i++) {
        $state = Get-LauncherState
        if ($state -eq 'idle') { return }
        if (($i % 20) -eq 0) { Write-Say ('An update is in progress (state ' + $state + '); waiting for it to end') }
        Start-Sleep -Seconds 3
    }
    Fail 1 ('An update is still in progress after ' + [int]($script:IdleBudgetSeconds / 60) + ' minutes. Nothing was changed; run this script again later.')
}

# The start entry is disabled from Stop-Entry until the new entry is written. A
# forced end in between (a dropped session) leaves it disabled: running this
# script again finishes or restores.
function Write-DoNotClose {
    Write-Say 'The start entry is off from here until the new one is written (a few minutes).'
    Write-Say 'Do not close this window. If it is closed, the agent stays off, also after a restart, until this script runs again.'
}

# Replaces the launcher by rename; the previous one is kept for the way back.
function Install-LauncherFile {
    $new = $script:LauncherPath + '.new'
    Copy-Item -LiteralPath $script:TmpLauncher -Destination $new -Force
    Set-AdminOwner $new
    if (Test-Path -LiteralPath $script:LauncherPath) {
        Copy-Item -LiteralPath $script:LauncherPath -Destination $script:LauncherPrev -Force
        Set-AdminOwner $script:LauncherPrev
        $script:LauncherSaved = $true
    }
    Move-Item -LiteralPath $new -Destination $script:LauncherPath -Force
}

function Install-Everything {
    Write-Say ('Case: ' + $script:Case)
    Confirm-AllFolders
    # Missing items are fine here; the full check runs once the launcher is in.
    Invoke-Check $true
    $configExisted = Test-Path -LiteralPath $script:ConfigFile

    # A running trial must not be cut off; nothing is changed yet.
    if ($script:Case -eq 'upgrade') { Wait-LauncherIdle }
    # Nothing is changed unless the time left covers the waits after the change.
    $used = ((Get-Date) - $script:StartTime).TotalSeconds
    if ($used -gt ($script:OverallSeconds - $script:WaitHealthySeconds - $script:WaitTrialSeconds - 60)) {
        Fail 1 ('This run was too slow before the change (limit ' + [int]($script:OverallSeconds / 60) + ' minutes in all). Nothing was changed; run this script again.')
    }
    Save-Backup
    if (-not $configExisted) {
        Write-Say ('Writing ' + $script:ConfigFile + ' (SYSTEM and Administrators only, remote features off)')
        Write-Config
        $script:ConfigCreated = $true
    } else {
        Write-Say ('Keeping the existing configuration (' + $script:ConfigFile + ')')
        if ($script:ServerArg.Length -gt 0 -or $script:KeyArg.Length -gt 0 -or $script:BootstrapArg.Length -gt 0) {
            Write-Say 'The server and key parameters are ignored: a configuration already exists.'
        }
    }

    # The entry must be stopped before staging: stage needs the launcher lock,
    # and a running launcher cannot be replaced.
    if ($script:Case -eq 'upgrade') {
        Write-DoNotClose
        Write-Say 'Stopping the start entry'
        $script:EntryTouched = $true
        if (-not (Stop-Entry)) { Stop-AndRestore 'The start entry did not stop.' }
    }
    Write-Say 'Installing the launcher'
    Install-LauncherFile
    Invoke-Check $false

    Write-Say 'Staging the agent for its trial'
    Invoke-Stage

    if ($script:Case -eq 'move') { Write-DoNotClose }
    Write-Say 'Writing the start entry and starting it'
    $script:EntryTouched = $true
    if ($script:Case -eq 'move') {
        if (-not (Stop-Entry)) { Stop-AndRestore 'The old start entry did not stop.' }
    }
    if (-not (Install-Task (Get-TaskXmlText))) { Stop-AndRestore 'Could not write the start entry.' }
    if (-not (Start-Entry)) { Stop-AndRestore 'Task Scheduler would not start the entry.' }

    if ($script:Case -eq 'upgrade') { Wait-Healthy }
    if ($script:StagedId.Length -gt 0) {
        Write-Say ('Waiting for the agent trial (up to ' + [int]($script:WaitTrialSeconds / 60) + ' minutes)')
        Wait-Id $script:StagedId
    } else {
        Wait-Healthy
    }

    if ($script:Case -eq 'move' -and (Test-Path -LiteralPath $script:OldAgent)) {
        Remove-Item -LiteralPath $script:OldAgent -Force
    }
    if (Test-Path -LiteralPath $script:BackupDir) { Remove-Item -LiteralPath $script:BackupDir -Recurse -Force }
    $script:CanRestore = $false
    Write-Say ('Done. rIOt agent ' + $script:StampVersion + ' is managed by riot-launcher.')
}

function Initialize-Paths {
    # Known-folder API, not environment variables (SEC-002).
    $script:ProgramFiles = [Environment]::GetFolderPath('ProgramFiles')
    $script:ProgramData = [Environment]::GetFolderPath('CommonApplicationData')
    $system = [Environment]::GetFolderPath('System')
    $script:Schtasks = Join-Path $system 'schtasks.exe'
    $script:RiotProgramDir = Join-Path $script:ProgramFiles 'riot'
    $script:BinDir = Join-Path $script:RiotProgramDir 'bin'
    $script:LauncherPath = Join-Path $script:BinDir 'riot-launcher.exe'
    $script:LauncherPrev = Join-Path $script:BinDir 'riot-launcher.previous.exe'
    $script:AgentPath = Join-Path $script:BinDir 'riot-agent.exe'
    $script:AgentPrev = Join-Path $script:BinDir 'riot-agent.previous.exe'
    $script:AgentNew = Join-Path $script:BinDir 'riot-agent.new.exe'
    $script:OldAgent = Join-Path $script:RiotProgramDir 'riot-agent.exe'
    $script:RiotDataDir = Join-Path $script:ProgramData 'riot'
    $script:StateDir = Join-Path $script:RiotDataDir 'launcher'
    $script:LogDir = Join-Path $script:RiotDataDir 'logs'
    $script:BackupDir = Join-Path $script:RiotDataDir 'install-backup'
    $script:ConfigFile = Join-Path $script:RiotDataDir 'agent.yaml'
}

function Main {
    $script:ServerArg = $Server
    $script:KeyArg = $Key
    $script:BootstrapArg = $BootstrapKey
    $script:KeyFileArg = $KeyFile
    $script:BootstrapFileArg = $BootstrapKeyFile
    $script:FingerprintArg = $Fingerprint
    $script:AssetDirArg = $AssetDir

    Read-Inputs
    if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) { Fail 2 'This script is for Windows.' }
    if (-not [Environment]::Is64BitProcess) { Fail 2 'Run this script in 64-bit Windows PowerShell.' }
    $principal = New-Object System.Security.Principal.WindowsPrincipal([System.Security.Principal.WindowsIdentity]::GetCurrent())
    if (-not $principal.IsInRole([System.Security.Principal.WindowsBuiltInRole]::Administrator)) {
        Fail 2 'Run this script as Administrator (an elevated prompt).'
    }
    Assert-Stamp
    $script:ScriptFile = $PSCommandPath
    if ([string]::IsNullOrEmpty($script:ScriptFile) -or -not (Test-Path -LiteralPath $script:ScriptFile -PathType Leaf)) {
        Fail 2 'This script must run from a file. Download it, then run it with -File.'
    }
    Initialize-Paths

    New-TempDir
    $script:TmpLauncher = Join-Path $script:TmpDir 'riot-launcher.exe'
    Get-Assets
    Test-Downloads
    Write-Say ('rIOt agent installer ' + $script:StampVersion + ' (Windows amd64): release files verified')

    # Before anything is read or created (SEC-001).
    Invoke-Check $true

    Resume-Interrupted
    $script:Case = Find-Case
    if ($script:Case -ne 'upgrade' -and -not (Test-Path -LiteralPath $script:ConfigFile) -and $script:ServerArg.Length -eq 0) {
        Fail 2 'A first install needs -Server. Nothing was changed.'
    }
    Assert-NotOlder
    if (Test-NothingToDo) {
        Write-Say ('Nothing to do: launcher and agent are already at ' + $script:StampVersion + '.')
        return
    }
    Install-Everything
}

function Invoke-Script {
    try {
        Main
    } catch {
        if ($_.Exception.Message -ne 'RIOT_EXIT') {
            [Console]::Error.WriteLine('ERROR: unexpected failure: ' + $_.Exception.Message)
            $script:ExitCode = 1
        }
    } finally {
        # The single exit point: from Save-Backup on, every failure restores,
        # and keeps its own exit code unless the restore itself fails.
        if ($script:ExitCode -ne 0 -and $script:CanRestore -and -not $script:NoRestore) {
            $script:CanRestore = $false
            Write-Say 'Putting the former state back'
            try {
                if (-not (Restore-Former $script:Case)) { Write-ManualStep; $script:ExitCode = 7 }
            } catch { Write-ManualStep; $script:ExitCode = 7 }
        }
        try { Remove-TempDir } catch { }
    }
    exit $script:ExitCode
}

# Everything runs from here, so a cut or changed file cannot run in part.
Invoke-Script
