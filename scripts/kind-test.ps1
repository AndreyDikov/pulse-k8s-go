# Run from PowerShell after deploy.ps1.
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
Set-Location "$PSScriptRoot/.."
$env:KUBECONFIG = Join-Path $PWD '.cache/kubeconfig'
if ((kubectl config current-context) -ne 'kind-pulse-lab') { throw 'Unexpected context' }
New-Item -ItemType Directory -Force evidence/local | Out-Null
$failedTests = [System.Collections.Generic.List[string]]::new()
function Invoke-PulseLoad([string]$Name,[int]$Rate,[int]$Seconds) {
    $url='http://ingress-nginx-controller.ingress-nginx.svc.cluster.local/analyze'
    kubectl run $Name --image=pulse:v1 --image-pull-policy=Never --restart=Never --command -- /load -host pulse.local -url $url -rate $Rate -seconds $Seconds
    kubectl wait --for=condition=Ready "pod/$Name" --timeout=60s
    kubectl logs -f $Name | Tee-Object "evidence/local/$Name.log"
    kubectl delete pod $Name --wait=false
    if (!(Select-String -Path "evidence/local/$Name.log" -Pattern 'offset=-1 .* failed=0 ')) {
        $failedTests.Add($Name)
        Write-Warning "Check $Name. Continuing to collect measurements."
    }
}
$watch=Start-Job -ArgumentList $env:KUBECONFIG -ScriptBlock {
    param($config)
    $env:KUBECONFIG=$config
    while ($true) {
        Get-Date -AsUTC -Format o
        kubectl get hpa pulse --no-headers
        kubectl get deploy pulse --no-headers
        Start-Sleep 10
    }
}
try {
    Invoke-PulseLoad steady 500 300
    Invoke-PulseLoad peak 1200 60
} finally {
    Stop-Job $watch
    Receive-Job $watch | Set-Content evidence/local/scaling.log
    Remove-Job $watch
    kubectl describe hpa pulse | Set-Content evidence/local/hpa.txt
}
if ($failedTests.Count) { throw "Errors in $failedTests. See evidence/local." }
