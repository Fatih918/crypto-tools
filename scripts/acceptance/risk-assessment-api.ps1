[CmdletBinding()]
param(
    [string]$BaseUrl = "http://127.0.0.1:18080",
    [string]$AssetId = "10000000-0000-4000-8000-000000000001"
)

$ErrorActionPreference = "Stop"
$BaseUrl = $BaseUrl.TrimEnd("/")
$collectionUrl = "$BaseUrl/api/v1/intelligence/risk-assessments"

function Invoke-ApiRequest {
    param(
        [Parameter(Mandatory = $true)][string]$Method,
        [Parameter(Mandatory = $true)][string]$Uri,
        [Parameter(Mandatory = $true)][int]$ExpectedStatus,
        [string]$Body
    )

    $parameters = @{
        Method = $Method
        Uri = $Uri
        UseBasicParsing = $true
        Headers = @{ Accept = "application/json" }
    }
    if ($PSBoundParameters.ContainsKey("Body")) {
        $parameters.ContentType = "application/json"
        $parameters.Body = $Body
    }

    try {
        $response = Invoke-WebRequest @parameters
        $status = [int]$response.StatusCode
        $content = [string]$response.Content
    }
    catch {
        $response = $_.Exception.Response
        if ($null -eq $response) { throw }
        $status = [int]$response.StatusCode
        $content = ""
        if ($null -ne $response.GetResponseStream()) {
            $reader = New-Object System.IO.StreamReader($response.GetResponseStream())
            try { $content = $reader.ReadToEnd() } finally { $reader.Dispose() }
        }
    }

    if ($status -ne $ExpectedStatus) {
        throw "$Method $Uri returned HTTP $status; expected $ExpectedStatus. Body: $content"
    }
    return [pscustomobject]@{ Status = $status; Content = $content }
}

if ($AssetId -notmatch '^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$') {
    throw "AssetId must be a canonical lowercase UUID."
}

$assessmentId = [guid]::NewGuid().ToString()
$missingId = [guid]::NewGuid().ToString()
$payload = @{
    id = $assessmentId
    asset_id = $AssetId
    generated_at = [DateTime]::UtcNow.ToString("yyyy-MM-ddTHH:mm:ss.fffZ")
    policy = @{
        version = "local-acceptance-v1"
        dimensions = @(
            @{
                dimension = "contract"
                weight_bps = 10000
                required_metrics = @("source_code_verified")
                minimum_coverage_bps = 10000
            }
        )
        minimum_overall_coverage_bps = 10000
        severity_points = @{
            informational = 0
            low = 2000
            medium = 4000
            high = 7000
            critical = 10000
        }
        unavailable_evidence = @{
            missing = "exclude_from_dimension_score"
            stale = "exclude_from_dimension_score"
            unsupported = "exclude_from_dimension_score"
            conflicted = "exclude_from_dimension_score"
        }
    }
    evidence = @()
    metric_assessments = @()
}
$json = $payload | ConvertTo-Json -Depth 20 -Compress

Write-Host "1/4 POST create snapshot..."
$created = Invoke-ApiRequest -Method POST -Uri $collectionUrl -ExpectedStatus 201 -Body $json
$createdData = ($created.Content | ConvertFrom-Json).data
if ($createdData.id -ne $assessmentId) { throw "Create response ID does not match submitted ID." }
if ($createdData.status -ne "insufficient_data") { throw "Expected insufficient_data; received '$($createdData.status)'." }
if ($createdData.snapshot_sha256 -notmatch '^[0-9a-f]{64}$') { throw "Create response does not contain a valid SHA-256 digest." }
Write-Host "   PASS: created $assessmentId with explicit insufficient_data status."

Write-Host "2/4 GET persisted snapshot..."
$read = Invoke-ApiRequest -Method GET -Uri "$collectionUrl/$assessmentId" -ExpectedStatus 200
$readData = ($read.Content | ConvertFrom-Json).data
if ($readData.id -ne $assessmentId -or $readData.snapshot_sha256 -ne $createdData.snapshot_sha256) {
    throw "GET response does not match the created snapshot ID and digest."
}
Write-Host "   PASS: GET returned the persisted snapshot with the same digest."

Write-Host "3/4 POST duplicate ID..."
[void](Invoke-ApiRequest -Method POST -Uri $collectionUrl -ExpectedStatus 409 -Body $json)
Write-Host "   PASS: duplicate snapshot ID returns HTTP 409."

Write-Host "4/4 GET missing snapshot..."
[void](Invoke-ApiRequest -Method GET -Uri "$collectionUrl/$missingId" -ExpectedStatus 404)
Write-Host "   PASS: unknown snapshot ID returns HTTP 404."

Write-Host ""
Write-Host "M10.7.5 HTTP acceptance passed."
Write-Host "Assessment ID: $assessmentId"
Write-Host "Asset ID:      $AssetId"
Write-Host "SHA-256:       $($readData.snapshot_sha256)"
Write-Host "Note: bounded local smoke test; no tampering or production-scale validation performed."
