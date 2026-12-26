#!/usr/bin/env bash
set -euo pipefail
mkdir -p evidence .cache
export KUBECONFIG="$PWD/.cache/kubeconfig"
docker build -t pulse:v1 . &
build_pid=$!
if ! kind get clusters | grep -qx pulse-lab; then
  kind create cluster --name pulse-lab --image kindest/node:v1.33.1 --wait 2m
fi
kind export kubeconfig --name pulse-lab
kubectl get nodes -o wide
curl -fsSL --retry 3 https://github.com/kubernetes-sigs/metrics-server/releases/download/v0.7.2/components.yaml | sed '/- --secure-port=/a\        - --kubelet-insecure-tls' | kubectl apply -f -
curl -fsSL --retry 3 https://raw.githubusercontent.com/kubernetes/ingress-nginx/controller-v1.13.3/deploy/static/provider/cloud/deploy.yaml | sed 's/type: LoadBalancer/type: NodePort/' | kubectl apply -f -
helm upgrade --install redis https://charts.bitnami.com/bitnami/redis-20.11.4.tgz -f k8s/redis.yaml
helm upgrade --install monitor https://github.com/prometheus-community/helm-charts/releases/download/prometheus-27.32.0/prometheus-27.32.0.tgz -f monitoring/prom.yaml
kubectl create configmap dashboards --from-file=monitoring/traffic.json --from-file=monitoring/anomalies.json --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f monitoring/grafana.yaml
wait "$build_pid"
docker image inspect pulse:v1 --format 'image_bytes={{.Size}}'
kind load docker-image pulse:v1 --name pulse-lab
kubectl rollout status -n ingress-nginx deploy/ingress-nginx-controller --timeout=240s
for attempt in {1..12}; do
  if kubectl apply -f k8s/app.yaml; then break; fi
  if [[ $attempt == 12 ]]; then exit 1; fi
  sleep 5
done
kubectl rollout restart deploy/pulse
for dep in redis-master pulse monitor-prometheus-server grafana; do
  kubectl rollout status deploy/$dep --timeout=240s
done
kubectl rollout status -n kube-system deployment/metrics-server --timeout=180s
kubectl get pod,svc,ingress,hpa -o wide
helm list
kubectl exec deploy/redis-master -- redis-cli config get maxmemory-policy
kubectl top pods || true
