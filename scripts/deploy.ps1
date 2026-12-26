# PowerShell 7.4+ on Windows, Docker Desktop in Linux container mode.
[CmdletBinding()]
param([switch]$UseLocalImage, [switch]$Preload)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
Set-Location "$PSScriptRoot/.."
New-Item -ItemType Directory -Force .cache,evidence | Out-Null
$env:KUBECONFIG = Join-Path $PWD '.cache/kubeconfig'
if ('pulse-lab' -notin @(kind get clusters)) {
    kind create cluster --name pulse-lab --image kindest/node:v1.33.1 --wait 2m
}
kind export kubeconfig --name pulse-lab
kubectl get nodes -o wide
function Get-LabAsset([string]$Name,[string]$Url) {
    if (!(Test-Path ".cache/$Name")) {
        curl.exe -fsSL --retry 3 $Url -o ".cache/$Name"
    }
}
Get-LabAsset 'metrics.yaml' 'https://github.com/kubernetes-sigs/metrics-server/releases/download/v0.7.2/components.yaml'
Get-LabAsset 'ingress.yaml' 'https://raw.githubusercontent.com/kubernetes/ingress-nginx/controller-v1.13.3/deploy/static/provider/cloud/deploy.yaml'
Get-LabAsset 'redis.tgz' 'https://charts.bitnami.com/bitnami/redis-20.11.4.tgz'
Get-LabAsset 'prom.tgz' 'https://github.com/prometheus-community/helm-charts/releases/download/prometheus-27.32.0/prometheus-27.32.0.tgz'
if (!$UseLocalImage) { docker build -t pulse:v1 . }
docker image inspect pulse:v1 --format 'image_bytes={{.Size}}'
$images = @('pulse:v1')
if ($Preload) {
    $images += @('redis:7.4-alpine','grafana/grafana:12.1.1','prom/prometheus:v3.5.0','prom/alertmanager:v0.28.1',
        'registry.k8s.io/metrics-server/metrics-server:v0.7.2','registry.k8s.io/ingress-nginx/controller:v1.13.3',
        'registry.k8s.io/ingress-nginx/kube-webhook-certgen:v1.6.3')
}
# Docker Desktop keeps multi-architecture indexes without every platform blob.
# Import only the architecture used by the running Kind node.
$arch = kubectl get node pulse-lab-control-plane -o jsonpath='{.status.nodeInfo.architecture}'
docker image save --platform "linux/$arch" @images | docker exec -i pulse-lab-control-plane ctr -n k8s.io images import --platform "linux/$arch" -
(Get-Content .cache/metrics.yaml -Raw).Replace('- --secure-port=10250',"- --secure-port=10250`n        - --kubelet-insecure-tls") | kubectl apply -f -
$nginx=(Get-Content .cache/ingress.yaml -Raw).Replace('type: LoadBalancer','type: NodePort')
if ($Preload) {
    $nginx=$nginx -replace '@sha256:[a-f0-9]{64}', ''
}
$nginx | kubectl apply -f -
helm upgrade --install redis .cache/redis.tgz -f k8s/redis.yaml
helm upgrade --install monitor .cache/prom.tgz -f monitoring/prom.yaml
kubectl create configmap dashboards --from-file=monitoring/traffic.json --from-file=monitoring/anomalies.json --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f monitoring/grafana.yaml
kubectl rollout status -n ingress-nginx deploy/ingress-nginx-controller --timeout=240s
for ($try=1;$try -le 12;$try++) {
    try { kubectl apply -f k8s/app.yaml; break }
    catch { if ($try -eq 12) { throw }; Start-Sleep 5 }
}
kubectl rollout restart deploy/pulse
foreach ($deployment in 'redis-master','pulse','monitor-prometheus-server','grafana') {
    kubectl rollout status "deploy/$deployment" --timeout=240s
}
kubectl rollout status -n kube-system deployment/metrics-server --timeout=180s
kubectl get pod,svc,ingress,hpa -o wide
helm list
kubectl exec deploy/redis-master -- redis-cli config get maxmemory-policy
