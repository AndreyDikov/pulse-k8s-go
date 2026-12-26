#!/usr/bin/env bash
set -euo pipefail
mkdir -p evidence
docker compose up -d --build
trap 'docker compose down' EXIT
curl -fsS --retry 8 --retry-all-errors http://127.0.0.1:18088/ready
python3 scripts/check.py | tee evidence/edge-check.log
docker compose run --rm load | tee evidence/edge-load.log
locust -f scripts/locustfile.py --host http://127.0.0.1:18088 --headless -u 50 -r 50 -t 300s --csv evidence/locust --only-summary 2>&1 | tee evidence/locust.log
