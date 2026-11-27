<#
  P9-T3 group verification support.

  Prerequisites: local stack running (make up) and two verified test accounts.
  Run:
    powershell -NoProfile -ExecutionPolicy Bypass -File apps/mobile/scripts/verify-groups.ps1 `
      -AccessToken '<owner bearer token>' -MemberAccessToken '<member bearer token>' `
      -MemberUserId '<member user id>'

  The script exercises group creation, rename, role changes, owner protection,
  removal, and the removed member's BOLA check. It prints identifiers and status
  codes only; access tokens and message content are never logged.
#>
param(
  [string]$ApiUrl = 'http://127.0.0.1:8080',
  [Parameter(Mandatory = $true)]
  [string]$AccessToken,
  [Parameter(Mandatory = $true)]
  [string]$MemberAccessToken,
  [Parameter(Mandatory = $true)]
  [string]$MemberUserId,
  [string]$GroupName = 'Nova P9 verification'
)

$ErrorActionPreference = 'Stop'

function Read-JsonBody {
  param([object]$Raw)
  if ($null -eq $Raw) {
    return $null
  }
  if ($Raw -is [string]) {
    if ($Raw.Trim() -eq '') {
      return $null
    }
    return $Raw | ConvertFrom-Json
  }
  return $Raw
}

function Invoke-GroupApi {
  param(
    [Parameter(Mandatory = $true)][string]$Method,
    [Parameter(Mandatory = $true)][string]$Path,
    [Parameter(Mandatory = $true)][string]$Token,
    [object]$Body
  )
  $headers = @{
    Authorization    = "Bearer $Token"
    'X-Nova-Client' = 'android'
    Accept           = 'application/json'
  }
  $options = @{
    Uri             = "$ApiUrl/v1$Path"
    Method          = $Method
    Headers         = $headers
    TimeoutSec      = 30
    UseBasicParsing = $true
  }
  if ($null -ne $Body) {
    $headers['Content-Type'] = 'application/json'
    $options['Body'] = ($Body | ConvertTo-Json -Depth 8 -Compress)
  }
  try {
    $response = Invoke-WebRequest @options
    return [pscustomobject]@{
      Status = [int]$response.StatusCode
      Body   = (Read-JsonBody -Raw $response.Content)
    }
  } catch {
    $response = $_.Exception.Response
    if ($null -eq $response) {
      throw "Request $Method $Path failed: $($_.Exception.Message)"
    }
    $status = [int]$response.StatusCode
    $content = ''
    $stream = $response.GetResponseStream()
    if ($null -ne $stream) {
      $reader = New-Object System.IO.StreamReader($stream)
      $content = $reader.ReadToEnd()
      $reader.Dispose()
    }
    return [pscustomobject]@{
      Status = $status
      Body   = (Read-JsonBody -Raw $content)
    }
  }
}

function Assert-Status {
  param(
    [Parameter(Mandatory = $true)]$Response,
    [Parameter(Mandatory = $true)][int]$Expected,
    [Parameter(Mandatory = $true)][string]$Label
  )
  if ($Response.Status -ne $Expected) {
    throw "$Label failed: expected $Expected, got $($Response.Status)"
  }
  Write-Host "$Label`: $($Response.Status)"
}

Write-Host '== P9 group API verification =='

$health = Invoke-RestMethod -Uri "$ApiUrl/healthz" -TimeoutSec 10
Write-Host "healthz: $($health.status)"

$owner = Invoke-GroupApi -Method GET -Path '/users/me' -Token $AccessToken
Assert-Status -Response $owner -Expected 200 -Label 'owner profile'
$ownerId = $owner.Body.id

$created = Invoke-GroupApi -Method POST -Path '/conversations' -Token $AccessToken -Body @{
  type       = 'group'
  name       = $GroupName
  member_ids = @($MemberUserId)
}
Assert-Status -Response $created -Expected 201 -Label 'group create'
$groupId = $created.Body.id

$detail = Invoke-GroupApi -Method GET -Path "/conversations/$groupId" -Token $AccessToken
Assert-Status -Response $detail -Expected 200 -Label 'owner group read'
if ($detail.Body.role -ne 'owner') {
  throw 'creator is not the group owner'
}
if ($detail.Body.members.Count -ne 2) {
  throw "expected 2 members, got $($detail.Body.members.Count)"
}
if ($detail.Body.events.Count -lt 2) {
  throw 'group creation events are missing'
}
Write-Host "group id: $groupId; members: $($detail.Body.members.Count); events: $($detail.Body.events.Count)"

$renamed = Invoke-GroupApi -Method PATCH -Path "/conversations/$groupId" -Token $AccessToken -Body @{
  name = "$GroupName renamed"
}
Assert-Status -Response $renamed -Expected 200 -Label 'owner rename'

$promoted = Invoke-GroupApi -Method PATCH -Path "/conversations/$groupId/members/$MemberUserId" -Token $AccessToken -Body @{
  role = 'admin'
}
Assert-Status -Response $promoted -Expected 200 -Label 'owner promotes admin'

$ownerRemoval = Invoke-GroupApi -Method DELETE -Path "/conversations/$groupId/members/$ownerId" -Token $MemberAccessToken
Assert-Status -Response $ownerRemoval -Expected 403 -Label 'admin cannot remove owner'

$demoted = Invoke-GroupApi -Method PATCH -Path "/conversations/$groupId/members/$MemberUserId" -Token $AccessToken -Body @{
  role = 'member'
}
Assert-Status -Response $demoted -Expected 200 -Label 'owner demotes member'

$removed = Invoke-GroupApi -Method DELETE -Path "/conversations/$groupId/members/$MemberUserId" -Token $AccessToken
Assert-Status -Response $removed -Expected 204 -Label 'owner removes member'

$bola = Invoke-GroupApi -Method GET -Path "/conversations/$groupId" -Token $MemberAccessToken
Assert-Status -Response $bola -Expected 404 -Label 'removed member read (BOLA)'

$ownerAfter = Invoke-GroupApi -Method GET -Path "/conversations/$groupId" -Token $AccessToken
Assert-Status -Response $ownerAfter -Expected 200 -Label 'owner group read after removal'
if ($ownerAfter.Body.members.Count -ne 1) {
  throw "expected 1 remaining member, got $($ownerAfter.Body.members.Count)"
}

Write-Host @'

== On-device checklist (Expo Go / dev build) ==
 1. Sign in as owner and member on separate devices (or clear app data to switch).
 2. Owner: Chats -> New group -> search the member, add them, and create.
 3. Owner and member: open the group; both see "created the group" and
    "added" system messages with no message content in them.
 4. Member sends a text message; both devices decrypt and display it.
 5. Owner: Group info -> rename, promote the member to admin, add a third user,
    then demote and remove the member. Every change appears as a system message.
 6. Removed member: pull to refresh; the group is gone from Chats and its
    device receives no new envelopes for this conversation.
 7. Owner: Group info -> Leave group is blocked while it is the last owner.
 8. Promote another owner, then leave; the remaining owner keeps the group.
 9. Confirm Web and Mobile stay in sync after each mutation without a reload.

All API checks passed; complete the on-device checklist before checking P9-T3.
'@
