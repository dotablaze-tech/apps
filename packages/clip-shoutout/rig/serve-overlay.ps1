# Fallback static server for overlay/, used only if Streamer.bot's HTTP Server folder mapping
# does not serve the page (see README.md). Serves http://127.0.0.1:<Port>/clipso/ from the
# overlay folder next to this script. Binding 127.0.0.1 needs no admin rights or urlacl.
#   powershell -NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File serve-overlay.ps1
param([int]$Port = 7475, [string]$Root = (Join-Path $PSScriptRoot '..\overlay'))

$Root = (Resolve-Path $Root).Path.TrimEnd('\', '/') + [IO.Path]::DirectorySeparatorChar
$types = @{ '.html' = 'text/html; charset=utf-8'; '.js' = 'text/javascript'; '.css' = 'text/css';
            '.ttf' = 'font/ttf'; '.svg' = 'image/svg+xml'; '.png' = 'image/png'; '.json' = 'application/json' }
$listener = [System.Net.HttpListener]::new()
$listener.Prefixes.Add("http://127.0.0.1:$Port/")
$listener.Start()
Write-Host "serving $Root at http://127.0.0.1:$Port/clipso/"
while ($listener.IsListening) {
    $ctx = $listener.GetContext()
    $res = $ctx.Response
    try {
        $rel = [Uri]::UnescapeDataString($ctx.Request.Url.AbsolutePath)
        $file = $null
        if ($rel.StartsWith('/clipso/')) {
            $rel = $rel.Substring(8)
            if ($rel -eq '') { $rel = 'index.html' }
            $full = [IO.Path]::GetFullPath((Join-Path $Root $rel))
            # Refuse anything that resolves outside the overlay folder.
            if ($full.StartsWith($Root, [StringComparison]::OrdinalIgnoreCase) -and (Test-Path $full -PathType Leaf)) { $file = $full }
        }
        if ($file) {
            $bytes = [IO.File]::ReadAllBytes($file)
            $ext = [IO.Path]::GetExtension($file).ToLowerInvariant()
            $res.ContentType = $(if ($types.ContainsKey($ext)) { $types[$ext] } else { 'application/octet-stream' })
            $res.Headers['Cache-Control'] = 'no-store'
            $res.OutputStream.Write($bytes, 0, $bytes.Length)
        } else {
            $res.StatusCode = 404
        }
    } catch {
        $res.StatusCode = 500
    } finally {
        $res.Close()
    }
}
