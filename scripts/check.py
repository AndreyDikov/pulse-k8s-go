"""Integration checks. Use an isolated, idle test instance."""
import json
import sys
import urllib.request
import urllib.error
from concurrent.futures import ThreadPoolExecutor

base = sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:18088"


def request(x=None, path="/analyze"):
    payload = None
    if x is not None:
        payload = json.dumps(dict(timestamp="2026-12-01T00:00:00Z", cpu=37, rps=x)).encode()
    req = urllib.request.Request(base + path, payload, {"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=5) as res:
        return json.load(res), res.headers.get("X-Cache")


try:
    request(-1)
    raise AssertionError("negative RPS accepted")
except urllib.error.HTTPError as err:
    assert err.code == 400
print("PASS negative RPS -> 400")
for i in range(50):
    request(490 + (i % 2) * 20)
result, _ = request(800)
print(json.dumps(result))
assert result["anomaly"] and result["forecast_rps"] == 500 and result["z_score"] == 30
assert result["rolling_rps"] == 506.2
print("PASS 50 samples + spike")
assert request()[0] == result
assert request() == (result, "HIT")
assert request(path="/analyze?cache=off")[0] == result
assert request(500)[0] == request()[0]
print("PASS cache hit, bypass, invalidation")
with ThreadPoolExecutor(max_workers=16) as pool:
    data = list(pool.map(request, [350] * 100))
assert len(data) == 100 and request()[0]["rolling_rps"] == 350
print("PASS 100 parallel submissions, consistent final window")
