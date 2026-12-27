# Shows every shoutout and raid Streamer.bot recorded.
#   powershell -File shoutout-history.ps1 -StreamerBotDir <folder that holds Streamer.bot.exe>
param([string]$StreamerBotDir = '<STREAMERBOT_DIR>')

Select-String -Path (Join-Path $StreamerBotDir 'logs\log_*.log') -Pattern '\[ClipShoutout\]' | ForEach-Object { $_.Line }
