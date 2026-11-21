<#
  P6-T2 manual verification script.

  Prerequisites: local stack running (make up) and Mailpit reachable.
  Run: powershell -NoProfile -ExecutionPolicy Bypass -File apps/mobile/scripts/verify-auth.ps1

  Part 1 exercises the exact mobile (`X-Nova-Client: ios`) auth contract the app uses:
  register -> verify -> login -> refresh rotation -> authenticated request.
  Part 2 prints the on-device checklist for the auth screens and SecureStore persistence.
#>
param(
  [string]$ApiUrl = 'http://127.0.0.1:8080',
  [string]$MailpitUrl = 'http://127.0.0.1:8025',
  [int]$TimeoutSeconds = 120
)

$ErrorActionPreference = 'Stop'

function Invoke-MobileApi {
  param(
    [string]$Method,
    [string]$Path,
    [hashtable]$Body
  )
  $headers = @{ 'X-Nova-Client' = 'ios' }
  $payload = if ($Body) { $Body | ConvertTo-Json -Compress } else { $null }
  try {
    return Invoke-RestMethod -Uri "$ApiUrl/v1$Path" -Method $Method -Headers $headers `
      -Body $payload -ContentType 'application/json' -TimeoutSec 90
  } catch {
    throw "$Method /v1$Path failed: $($_.Exception.Message)"
  }
}

function Get-VerificationToken {
  param([string]$To)
  $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
  while ((Get-Date) -lt $deadline) {
    try {
      $list = Invoke-RestMethod -Uri "$MailpitUrl/api/v1/messages" -TimeoutSec 5
      foreach ($message in $list.messages) {
        $recipients = (($message.To | ForEach-Object { $_.Address }) -join ',')
        if ($recipients -notlike "*$To*") {
          continue
        }
        $full = Invoke-RestMethod -Uri "$MailpitUrl/api/v1/message/$($message.ID)" -TimeoutSec 5
        $body = "$($full.Text)`n$($full.HTML)"
        $match = [regex]::Match($body, 'verify-email\?token=([^\s<>"'']+)')
        if ($match.Success) {
          return $match.Groups[1].Value
        }
      }
    } catch {
      # Mailpit may still be starting; keep polling until the deadline.
    }
    Start-Sleep -Milliseconds 500
  }
  throw "Timed out waiting for verification email to $To"
}

Write-Host '== P6-T2 manual auth verification =='

$health = Invoke-RestMethod -Uri "$ApiUrl/healthz" -TimeoutSec 10
Write-Host "healthz: $($health.status)"

$suffix = [guid]::NewGuid().ToString('N').Substring(0, 12)
$email = "nova-p6t2-$suffix@example.com"
$username = "p6t2_$suffix"
$password = 'Nova-Verify-1!x'

$registered = Invoke-MobileApi -Method POST -Path '/auth/register' -Body @{
  email = $email
  username = $username
  password = $password
}
if (-not $registered.verification_sent) {
  throw 'register response did not report verification_sent'
}
Write-Host "register: ok ($email)"

$verificationToken = Get-VerificationToken -To $email
Invoke-MobileApi -Method POST -Path '/auth/verify-email' -Body @{ token = $verificationToken } | Out-Null
Write-Host 'verify-email: ok'

$login = Invoke-MobileApi -Method POST -Path '/auth/login' -Body @{
  identifier = $email
  password = $password
}
if (-not $login.access_token) {
  throw 'mobile login omitted access_token'
}
if (-not $login.refresh_token) {
  throw 'mobile login omitted refresh_token (expected JSON body for ios client)'
}
Write-Host 'login (ios): access_token + refresh_token returned in JSON'

$rotated = Invoke-MobileApi -Method POST -Path '/auth/refresh' -Body @{
  refresh_token = $login.refresh_token
}
if (-not $rotated.access_token -or -not $rotated.refresh_token) {
  throw 'refresh response did not contain a token pair'
}
if ($rotated.refresh_token -eq $login.refresh_token) {
  throw 'refresh token did not rotate'
}
Write-Host 'refresh (ios): token pair rotated'

$me = Invoke-RestMethod -Uri "$ApiUrl/v1/users/me" -Headers @{
  Authorization = "Bearer $($rotated.access_token)"
  'X-Nova-Client' = 'ios'
}
if ($me.id -ne $login.user.id) {
  throw 'users/me returned a different identity than login'
}
Write-Host 'users/me: ok'

Write-Host @'

== On-device checklist (Expo Go / dev build) ==
1. Launch with no stored session: the login screen is shown (tabs are gated).
2. Register a new account; the "Check your email" screen appears.
3. Open Verify, paste the Mailpit token, and confirm verification succeeds.
4. Sign in; the bottom tabs appear. Force-quit and relaunch: the session is
   restored silently from SecureStore (no login screen flash).
5. Sign out; restart the app: the login screen is shown again and the stored
   refresh token is gone.
6. With MFA enabled on the account, sign in shows the code step before tabs.

All API checks passed; complete the on-device checklist before checking P6-T2.
'@
