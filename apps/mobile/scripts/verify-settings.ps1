<#
  P6-T5 manual verification script.

  Prerequisites: local stack running (make up) and an access token for a test
  account. Run:
    powershell -NoProfile -ExecutionPolicy Bypass -File apps/mobile/scripts/verify-settings.ps1 `
      -AccessToken '<bearer token>'

  Part 1 exercises the read-only authenticated settings endpoints the mobile
  screens call. Part 2 prints the on-device checklist for devices/security,
  privacy controls, and the app lock gate. No passwords or tokens are logged.
#>
param(
  [string]$ApiUrl = 'http://127.0.0.1:8080',
  [Parameter(Mandatory = $true)]
  [string]$AccessToken
)

$ErrorActionPreference = 'Stop'

function Invoke-SettingsApi {
  param([string]$Path)
  $headers = @{
    Authorization    = "Bearer $AccessToken"
    'X-Nova-Client' = 'ios'
  }
  try {
    return Invoke-RestMethod -Uri "$ApiUrl/v1$Path" -Method GET -Headers $headers -TimeoutSec 30
  } catch {
    throw "GET /v1$Path failed: $($_.Exception.Message)"
  }
}

Write-Host '== P6-T5 manual settings verification =='

$health = Invoke-RestMethod -Uri "$ApiUrl/healthz" -TimeoutSec 10
Write-Host "healthz: $($health.status)"

$devices = Invoke-SettingsApi -Path '/devices'
if ($null -eq $devices.items) {
  throw 'devices response omitted items'
}
Write-Host "devices: ok ($($devices.items.Count) returned)"

$sessions = Invoke-SettingsApi -Path '/auth/sessions'
if ($null -eq $sessions.items) {
  throw 'auth/sessions response omitted items'
}
Write-Host "auth/sessions: ok ($($sessions.items.Count) returned)"

Write-Host @'

== On-device checklist (Expo Go / dev build) ==
Devices & security:
 1. Open Profile -> Settings -> Devices and sessions; the active device and
    current session are labelled and cannot be revoked from this device.
 2. Revoke another session from the web app; the mobile list refreshes without
    a manual restart.
 3. In Security, change the password; other sessions are signed out and the
    current session stays signed in.
 4. Start TOTP setup, confirm a code, and record the one-time recovery codes.
    Disable TOTP again with the password plus a current code.
Privacy:
 5. Toggle "Hide message previews"; chat-list previews are blanked immediately
    and remain hidden after a full app restart.
 6. Toggle it off; previews return on the next chat event / restart.
 7. Use "Clear local messages"; decrypted text is removed from this device but
    the encrypted history can still be opened again from the server.
App lock:
 8. On a device with a passcode/biometric enrolled, enable App lock; the
    confirmation prompt must be completed before the toggle persists.
 9. Force-quit and relaunch; the app opens to the "Nova is locked" gate and
    authenticating with biometric/passcode reveals the tabs.
10. Background the app and return; it re-locks.
11. Cancel the unlock prompt; the gate stays locked. Disable the lock only after
    a successful confirmation.

All API checks passed; complete the on-device checklist before checking P6-T5.
'@
