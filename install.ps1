# Install moreco from its GitHub releases (Windows):
#
#   irm https://raw.githubusercontent.com/bruno-brant/moreco/main/install.ps1 | iex
#
# Environment variables:
#   MORECO_VERSION      version to install, e.g. v0.1.0 (default: the latest)
#   MORECO_INSTALL_DIR  where to put moreco.exe (default: %LOCALAPPDATA%\Programs\moreco)
#   MORECO_NO_MODIFY_PATH=1  never change your user PATH
#
# Downloads the zip for this CPU, checks it against the release's
# checksums.txt, installs moreco.exe, and adds its directory to your user PATH.
# Works in Windows PowerShell 5.1 and PowerShell 7.

# Everything runs inside a function: piped into iex, a script's own variables
# would land in your session, and `exit` would close your terminal.
function Install-Moreco {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # Invoke-WebRequest is very slow with the progress bar
    $repo = 'bruno-brant/moreco'

    # Windows PowerShell 5.1 may not offer TLS 1.2 by default; GitHub requires it.
    if ($PSVersionTable.PSVersion.Major -lt 6) {
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    }

    # The machine's CPU, not this process's: x64 PowerShell on an ARM64 machine
    # should still get the native build.
    $cpu = $env:PROCESSOR_ARCHITEW6432
    if (-not $cpu) { $cpu = $env:PROCESSOR_ARCHITECTURE }
    switch ($cpu) {
        'AMD64' { $arch = 'amd64' }
        'ARM64' { $arch = 'arm64' }
        default { throw "moreco-install: unsupported CPU '$cpu'; build from source: go install github.com/$repo/cmd/moreco@latest" }
    }
    try {
        $os = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
        if ($os -eq 'Arm64') { $arch = 'arm64' }
    } catch {}

    $version = $env:MORECO_VERSION
    if (-not $version) {
        # github.com/OWNER/REPO/releases/latest redirects to .../releases/tag/vX.Y.Z.
        # (GitHub's API would say too, but it allows only 60 requests an hour
        # per IP address without a token, which offices and CI runners share.)
        $request = [System.Net.HttpWebRequest]::Create("https://github.com/$repo/releases/latest")
        $request.AllowAutoRedirect = $false
        $request.Method = 'HEAD'
        $response = $request.GetResponse()
        try { $location = $response.Headers['Location'] } finally { $response.Close() }
        if ($location -notmatch '/releases/tag/([^/?#]+)$') {
            throw "moreco-install: couldn't find the latest release of $repo"
        }
        $version = $Matches[1]
    }
    if (-not $version.StartsWith('v')) { $version = "v$version" }

    $archive = "moreco_$($version.Substring(1))_windows_$arch.zip"
    $base = "https://github.com/$repo/releases/download/$version"

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("moreco-install-" + [Guid]::NewGuid())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        Write-Host "moreco-install: downloading moreco $version (windows/$arch)"
        $zip = Join-Path $tmp $archive
        $sums = Join-Path $tmp 'checksums.txt'
        try {
            Invoke-WebRequest -UseBasicParsing "$base/$archive" -OutFile $zip
            Invoke-WebRequest -UseBasicParsing "$base/checksums.txt" -OutFile $sums
        } catch {
            throw "moreco-install: download failed from $base ($($_.Exception.Message))"
        }

        $want = $null
        foreach ($line in Get-Content $sums) {
            $fields = $line -split '\s+'
            if ($fields.Count -ge 2 -and $fields[1] -eq $archive) { $want = $fields[0] }
        }
        if (-not $want) { throw "moreco-install: $archive is not in checksums.txt" }
        $got = (Get-FileHash -Algorithm SHA256 $zip).Hash
        if ($got -ne $want) { throw "moreco-install: checksum mismatch for $archive" }

        $unpacked = Join-Path $tmp 'unpacked'
        Expand-Archive -Path $zip -DestinationPath $unpacked

        $dir = $env:MORECO_INSTALL_DIR
        if (-not $dir) { $dir = Join-Path $env:LOCALAPPDATA 'Programs\moreco' }
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        $exe = Join-Path $dir 'moreco.exe'
        # A running moreco.exe can't be overwritten but can be renamed.
        if (Test-Path $exe) {
            $old = "$exe.old"
            Remove-Item -Force $old -ErrorAction SilentlyContinue
            Move-Item -Force $exe $old
        }
        Copy-Item (Join-Path $unpacked 'moreco.exe') $exe
        Remove-Item -Force "$exe.old" -ErrorAction SilentlyContinue
        Write-Host "moreco-install: installed $exe"
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }

    # Read and write the registry value as is: the user PATH may hold entries
    # like %USERPROFILE%\bin, which [Environment]::SetEnvironmentVariable would
    # expand for good.
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
    try {
        $userPath = $key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
        $entries = @($userPath -split ';' | Where-Object { $_ })
        $expanded = $entries | ForEach-Object { [Environment]::ExpandEnvironmentVariables($_).TrimEnd('\') }
        if ($expanded -contains $dir.TrimEnd('\')) {
            Write-Host "moreco-install: $dir is already on your user PATH"
        } elseif ($env:MORECO_NO_MODIFY_PATH -eq '1') {
            Write-Host "moreco-install: $dir is not on your PATH; add it to use moreco"
        } else {
            $key.SetValue('Path', (($entries + $dir) -join ';'), 'ExpandString')
            # Setting any variable this way tells Explorer to reload the
            # environment, so terminals opened from now on see the new PATH.
            [Environment]::SetEnvironmentVariable('MORECO_INSTALL_REFRESH', '1', 'User')
            [Environment]::SetEnvironmentVariable('MORECO_INSTALL_REFRESH', $null, 'User')
            Write-Host "moreco-install: added $dir to your user PATH (new terminals will see it)"
        }
    } finally {
        $key.Close()
    }
    # This session, too.
    if (-not (($env:Path -split ';') -contains $dir)) { $env:Path = "$dir;$env:Path" }

    & $exe version
}

Install-Moreco
