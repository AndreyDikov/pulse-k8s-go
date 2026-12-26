from datetime import datetime, timezone
from random import randint
from locust import FastHttpUser, constant_throughput, task


class Sensor(FastHttpUser):
    # 50 users x 10 iterations/second, one request per iteration.
    wait_time = constant_throughput(10)

    @task
    def ingest(self):
        event = {
            "timestamp": datetime.now(timezone.utc).isoformat(),
            "cpu": randint(20, 70),
            "rps": 900 if randint(1, 200) == 1 else randint(490, 510),
        }
        with self.client.post("/analyze", json=event, catch_response=True) as response:
            if response.status_code != 200 or "rolling_rps" not in response.json():
                response.failure("unexpected response")
