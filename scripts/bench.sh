#!/usr/bin/env bash
set -euo pipefail
export KUBECONFIG="$PWD/.cache/kubeconfig"
mkdir -p evidence
cd evidence
pids=()
cleanup(){ for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done; }
trap cleanup EXIT
forward(){
 kubectl -n "$1" port-forward "$2" "$3" >"../.cache/${3%:*}.log" 2>&1 &
 pids+=($!)
}
forward default svc/monitor-prometheus-server 19090:80
forward default svc/monitor-alertmanager 19093:9093
forward default svc/grafana 13000:3000
forward default deploy/pulse 16060:6060
forward ingress-nginx svc/ingress-nginx-controller 18080:80
sleep 4
curl -fsS --retry 6 --retry-connrefused localhost:13000/api/search > grafana.json
curl -sS localhost:13000/api/datasources/uid/pulse/health > datasource.json
curl -fsS --retry 5 --retry-all-errors -H 'Host: pulse.local' -H 'Content-Type: application/json' -d '{"timestamp":"2026-12-01T12:00:00Z","cpu":40,"rps":510}' localhost:18080/analyze | tee example.json
curl -fsS -H 'Host: pulse.local' localhost:18080/metrics > metrics-before.txt
url=http://ingress-nginx-controller.ingress-nginx.svc.cluster.local/analyze
load(){
 local name=$1
 shift
 kubectl run "$name" --image=pulse:v1 --image-pull-policy=Never --restart=Never --command -- /load "$@"
 kubectl wait --for=condition=Ready "pod/$name" --timeout=60s
 kubectl logs -f "$name" | tee "$name.log"
 kubectl get pod "$name" -o wide
 kubectl delete pod "$name" --wait=false
}
(
 while true; do
  date -u +%FT%TZ
  kubectl get hpa pulse --no-headers
  kubectl get deployment pulse --no-headers
  kubectl top pods -l app=pulse --no-headers || true
  sleep 10
 done
) > scaling.log 2>&1 &
pids+=($!)
(
 sleep 55
 curl -fsS localhost:16060/debug/pprof/profile?seconds=15 -o ../.cache/cpu.prof
 go tool pprof -top -nodecount=20 ../.cache/cpu.prof > pprof.txt
 curl -fsS localhost:19090/api/v1/alerts > rules.json
 curl -fsS localhost:19093/api/v2/alerts > alertmanager.json
 curl -fsS -H 'Host: pulse.local' localhost:18080/metrics > metrics-during.txt
) &
observer=$!
load steady -host pulse.local -url "$url" -rate 500 -seconds 300
wait "$observer" || echo "Check profile and alert responses"
kubectl describe hpa pulse > hpa.txt
load peak -host pulse.local -url "$url" -rate 1200 -seconds 60
kubectl get pods -o wide > pods.txt
kubectl get events --field-selector reason=SuccessfulRescale > rescale.txt
load cold -url 'http://pulse:8080/analyze?cache=off' -get -rate 500 -seconds 20
load warm -get -rate 500 -seconds 20
end=$(date +%s)
for pair in 'rps:sum(rate(pulse_events_total{job="kubernetes-pods"}[30s]))' 'p95:histogram_quantile(0.95,sum by(le)(rate(pulse_ingest_seconds_bucket{job="kubernetes-pods"}[30s])))' 'spikes:sum(increase(pulse_anomalies_total{job="kubernetes-pods"}[1m]))' 'pods:sum(up{job="kubernetes-pods",pod=~"pulse-.*"})'; do
 curl -fsSG localhost:19090/api/v1/query_range --data-urlencode "query=${pair#*:}" -d start=$((end-480)) -d end="$end" -d step=5 > "${pair%%:*}.json"
done
cat rescale.txt
for name in steady peak cold warm; do grep -q 'offset=-1 .* failed=0 ' "$name.log"; done
