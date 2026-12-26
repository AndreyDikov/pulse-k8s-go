# Save raw time series from the last 7 minutes without opening browser windows.
param([int]$Seconds=420)
$ErrorActionPreference='Stop'
$PSNativeCommandUseErrorActionPreference=$true
Set-Location "$PSScriptRoot/.."
$env:KUBECONFIG = Join-Path $PWD '.cache/kubeconfig'
if ((kubectl config current-context) -ne 'kind-pulse-lab') { throw 'Unexpected context' }
New-Item -ItemType Directory -Force evidence/local | Out-Null
$end=[DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
$start=$end-$Seconds
$queries=@{
    pods='sum(up{job="kubernetes-pods",pod=~"pulse-.*"})'
    rps='sum(rate(pulse_events_total{job="kubernetes-pods"}[30s]))'
    spikes='sum(increase(pulse_anomalies_total{job="kubernetes-pods"}[1m]))'
    p95='histogram_quantile(0.95,sum by(le)(rate(pulse_ingest_seconds_bucket{job="kubernetes-pods"}[30s])))'
    cpu='sum(rate(process_cpu_seconds_total{job="kubernetes-pods",pod=~"pulse-.*"}[30s]))'
}
foreach($key in $queries.Keys) {
    $query=[Uri]::EscapeDataString($queries[$key])
    $path="/api/v1/namespaces/default/services/http:monitor-prometheus-server:80/proxy/api/v1/query_range?query=$query&start=$start&end=$end&step=5"
    $raw=kubectl get --raw $path
    $raw | Set-Content "evidence/local/$key.json"
    "$key points=$(($raw|ConvertFrom-Json).data.result[0].values.Count)"
}
